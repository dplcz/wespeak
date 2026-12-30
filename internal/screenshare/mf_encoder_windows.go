//go:build windows && (amd64 || arm64)

package screenshare

import (
	"errors"
	"fmt"
	"runtime"
	"time"
	"unsafe"
)

// ListH264Encoders enumerates all hardware H.264 encoder MFTs plus the built-in CMSH264EncoderMFT.
func ListH264Encoders() ([]EncoderInfo, error) {
	var out []EncoderInfo
	var enumErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		needUninit, err := comInitMTA()
		if err != nil {
			enumErr = err
			return
		}
		if needUninit {
			defer procCoUninitialize.Call()
		}
		if err := mfAcquire(); err != nil {
			enumErr = err
			return
		}
		defer mfRelease()

		inInfo := mftRegisterTypeInfo{MajorType: mfMediaTypeVideo, Subtype: mfVideoFormatNV12}
		outInfo := mftRegisterTypeInfo{MajorType: mfMediaTypeVideo, Subtype: mfVideoFormatH264}
		var activatesPtr uintptr
		var count uint32
		flags := uintptr(mftEnumFlagHardware | mftEnumFlagSortAndFilter)
		hr, _, _ := procMFTEnumEx.Call(
			uintptr(unsafe.Pointer(&mftCategoryVideoEncoder)),
			flags,
			uintptr(unsafe.Pointer(&inInfo)),
			uintptr(unsafe.Pointer(&outInfo)),
			uintptr(unsafe.Pointer(&activatesPtr)),
			uintptr(unsafe.Pointer(&count)),
		)
		if !hrFailed(hr) && activatesPtr != 0 && count > 0 {
			activates := unsafe.Slice((*uintptr)(ptrFromUintptr(activatesPtr)), int(count))
			for i, act := range activates {
				if act == 0 {
					continue
				}
				name, _ := attrGetString(act, &mftFriendlyNameAttr)
				venStr, _ := attrGetString(act, &mftEnumHardwareVendorIDAttr)
				venID := parseVendorAttr(venStr)
				if name == "" {
					switch venID {
					case 0x10de:
						name = "NVIDIA Hardware H.264 Encoder MFT"
					case 0x8086:
						name = "Intel QuickSync H.264 Encoder MFT"
					case 0x1002:
						name = "AMD Hardware H.264 Encoder MFT"
					default:
						name = fmt.Sprintf("Hardware H.264 Encoder MFT (0x%04x)", venID)
					}
				}
				asyncVal, _ := attrGetUINT32(act, &mfTransformAsync)
				out = append(out, EncoderInfo{
					Index:    i,
					Name:     name,
					Hardware: true,
					VendorID: venID,
					Async:    asyncVal != 0,
				})
				comRelease(&activates[i])
			}
			procCoTaskMemFree.Call(activatesPtr)
		}
		out = append(out, EncoderInfo{
			Index:        -1,
			Name:         "Microsoft H264 Video Encoder MFT (Software)",
			Hardware:     false,
			BuiltinCLSID: true,
		})
	}()
	<-done
	return out, enumErr
}

type encReq struct {
	frame    *NV12Frame
	forceIDR bool
	bitrate  int
	kind     encReqKind
	resp     chan encResp
}

type encReqKind uint8

const (
	encReqEncode encReqKind = iota
	encReqBitrate
	encReqClose
)

type encResp struct {
	pkt *EncodedPacket
	err error
}

// MFEncoder runs a Windows Media Foundation H.264 encoder MFT on a dedicated MTA OS thread.
type MFEncoder struct {
	info  EncoderInfo
	reqCh chan encReq
	done  chan struct{}
}

// NewMFEncoder starts an H.264 encoder MFT. When cfg.ForceSoftware is false and cfg.PreferHW is true,
// it attempts hardware MFTs (matching cfg.HardwareIndex if >= 0) and falls back to CMSH264EncoderMFT
// only when cfg.HardwareIndex < 0.
func NewMFEncoder(cfg EncoderConfig) (*MFEncoder, error) {
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, errors.New("screenshare: invalid encoder dimensions")
	}
	cfg.Width &^= 1
	cfg.Height &^= 1
	if cfg.FPS <= 0 {
		cfg.FPS = 15
	}
	if cfg.BitrateBps <= 0 {
		cfg.BitrateBps = 750_000
	}
	if cfg.MaxBitrateBps <= 0 {
		cfg.MaxBitrateBps = int(float64(cfg.BitrateBps) * 1.35)
	}
	if cfg.GOPFrames <= 0 {
		cfg.GOPFrames = cfg.FPS * 4
	}
	if cfg.BufferMs <= 0 {
		cfg.BufferMs = 500
	}

	reqCh := make(chan encReq, 4)
	done := make(chan struct{})
	ready := make(chan struct {
		info EncoderInfo
		err  error
	}, 1)

	go func() {
		defer close(done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		needUninit, err := comInitMTA()
		if err != nil {
			ready <- struct {
				info EncoderInfo
				err  error
			}{err: err}
			return
		}
		if needUninit {
			defer procCoUninitialize.Call()
		}
		if err := mfAcquire(); err != nil {
			ready <- struct {
				info EncoderInfo
				err  error
			}{err: err}
			return
		}
		defer mfRelease()

		st, err := initMFEncoderState(cfg)
		if err != nil {
			ready <- struct {
				info EncoderInfo
				err  error
			}{err: err}
			return
		}
		defer st.close()

		ready <- struct {
			info EncoderInfo
			err  error
		}{info: st.info}

		st.loop(reqCh)
	}()

	res := <-ready
	if res.err != nil {
		<-done
		return nil, res.err
	}
	return &MFEncoder{
		info:  res.info,
		reqCh: reqCh,
		done:  done,
	}, nil
}

// Info describes the active encoder backend.
func (e *MFEncoder) Info() EncoderInfo { return e.info }

// Encode encodes one NV12 frame into an Annex-B H.264 access unit.
func (e *MFEncoder) Encode(frame *NV12Frame, forceIDR bool) (*EncodedPacket, error) {
	resp := make(chan encResp, 1)
	e.reqCh <- encReq{kind: encReqEncode, frame: frame, forceIDR: forceIDR, resp: resp}
	r := <-resp
	return r.pkt, r.err
}

// SetBitrate adjusts average bitrate live without recreating the MFT.
func (e *MFEncoder) SetBitrate(bitrateBps int) error {
	resp := make(chan encResp, 1)
	e.reqCh <- encReq{kind: encReqBitrate, bitrate: bitrateBps, resp: resp}
	return (<-resp).err
}

// Close shuts down the encoder MTA thread and releases all COM/D3D11 objects.
func (e *MFEncoder) Close() error {
	resp := make(chan encResp, 1)
	select {
	case e.reqCh <- encReq{kind: encReqClose, resp: resp}:
		<-resp
	case <-e.done:
	}
	<-e.done
	return nil
}

type mfEncoderState struct {
	cfg           EncoderConfig
	info          EncoderInfo
	activate      uintptr
	mft           uintptr
	codecAPI      uintptr
	meg           uintptr // IMFMediaEventGenerator (async hardware MFT)
	d3d           *d3d11VideoCtx
	inStreamID    uint32
	outStreamID   uint32
	outProvides   bool
	outBufSize    uint32
	frameIdx      int64
	frameDurHNS   int64
	params        ParamSetCache
	needInputQ    int // count of unconsumed METransformNeedInput events
	sampleScratch uintptr
}

func initMFEncoderState(cfg EncoderConfig) (*mfEncoderState, error) {
	if !cfg.ForceSoftware && cfg.PreferHW {
		st, err := tryInitHWEncoder(cfg)
		if err == nil {
			return st, nil
		}
		if cfg.HardwareIndex >= 0 {
			return nil, err
		}
	}
	return initSWEncoder(cfg)
}

func tryInitHWEncoder(cfg EncoderConfig) (*mfEncoderState, error) {
	inInfo := mftRegisterTypeInfo{MajorType: mfMediaTypeVideo, Subtype: mfVideoFormatNV12}
	outInfo := mftRegisterTypeInfo{MajorType: mfMediaTypeVideo, Subtype: mfVideoFormatH264}
	var activatesPtr uintptr
	var count uint32
	hr, _, _ := procMFTEnumEx.Call(
		uintptr(unsafe.Pointer(&mftCategoryVideoEncoder)),
		uintptr(mftEnumFlagHardware|mftEnumFlagSortAndFilter),
		uintptr(unsafe.Pointer(&inInfo)),
		uintptr(unsafe.Pointer(&outInfo)),
		uintptr(unsafe.Pointer(&activatesPtr)),
		uintptr(unsafe.Pointer(&count)),
	)
	if hrFailed(hr) || activatesPtr == 0 || count == 0 {
		return nil, fmt.Errorf("%w: no hardware H.264 encoder MFTs", ErrHardwareUnavailable)
	}
	activates := unsafe.Slice((*uintptr)(ptrFromUintptr(activatesPtr)), int(count))
	defer func() {
		for i := range activates {
			comRelease(&activates[i])
		}
		procCoTaskMemFree.Call(activatesPtr)
	}()

	var lastErr error
	for i, act := range activates {
		if cfg.HardwareIndex >= 0 && i != cfg.HardwareIndex {
			continue
		}
		name, _ := attrGetString(act, &mftFriendlyNameAttr)
		venStr, _ := attrGetString(act, &mftEnumHardwareVendorIDAttr)
		venID := parseVendorAttr(venStr)

		st, err := activateAndConfigEncoder(act, name, true, venID, i, cfg)
		if err == nil {
			activates[i] = 0 // ownership transferred to st.activate
			return st, nil
		}
		lastErr = fmt.Errorf("hw encoder[%d] %q: %w", i, name, err)
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("%w: hardware index %d not found", ErrHardwareUnavailable, cfg.HardwareIndex)
	}
	return nil, lastErr
}

func initSWEncoder(cfg EncoderConfig) (*mfEncoderState, error) {
	var mft uintptr
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidCMSH264EncoderMFT)),
		0,
		clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIMFTransform)),
		uintptr(unsafe.Pointer(&mft)),
	)
	if hrFailed(hr) || mft == 0 {
		if uint32(hr) == regdbEClassNotReg {
			return nil, fmt.Errorf("%w: CMSH264EncoderMFT not registered (REGDB_E_CLASSNOTREG)", ErrMediaFoundationMissing)
		}
		return nil, fmt.Errorf("screenshare: CoCreateInstance(CMSH264EncoderMFT): %#x", uint32(hr))
	}
	st := &mfEncoderState{
		cfg:         cfg,
		info:        EncoderInfo{Index: -1, Name: "Microsoft H264 Video Encoder MFT (Software)", Hardware: false, BuiltinCLSID: true},
		mft:         mft,
		frameDurHNS: 10_000_000 / int64(cfg.FPS),
	}
	if err := st.configure(); err != nil {
		st.close()
		return nil, err
	}
	return st, nil
}

func activateAndConfigEncoder(act uintptr, name string, hw bool, venID uint32, idx int, cfg EncoderConfig) (*mfEncoderState, error) {
	var mft uintptr
	if hr := comCall(act, vtActivateObject, uintptr(unsafe.Pointer(&iidIMFTransform)), uintptr(unsafe.Pointer(&mft))); hrFailed(hr) || mft == 0 {
		return nil, fmt.Errorf("ActivateObject %#x", uint32(hr))
	}
	st := &mfEncoderState{
		cfg:         cfg,
		info:        EncoderInfo{Index: idx, Name: name, Hardware: hw, VendorID: venID},
		activate:    act,
		mft:         mft,
		frameDurHNS: 10_000_000 / int64(cfg.FPS),
	}
	if err := st.configure(); err != nil {
		// Prevent caller defer from double-releasing act.
		st.activate = 0
		st.close()
		comCall(act, vtShutdownObject)
		return nil, err
	}
	return st, nil
}

func (s *mfEncoderState) configure() error {
	// Unlock async hardware MFTs before calling any IMFTransform methods.
	var attrs uintptr
	if !hrFailed(comCall(s.mft, vtMFTGetAttributes, uintptr(unsafe.Pointer(&attrs)))) && attrs != 0 {
		if asyncVal, ok := attrGetUINT32(attrs, &mfTransformAsync); ok && asyncVal != 0 {
			if err := attrSetUINT32(attrs, &mfTransformAsyncUnlock, 1); err != nil {
				comRelease(&attrs)
				return fmt.Errorf("async unlock: %w", err)
			}
			s.info.Async = true
			if meg, err := comQI(s.mft, &iidIMFMediaEventGenerator); err == nil {
				s.meg = meg
			}
		}
		_ = attrSetUINT32(attrs, &mfLowLatency, 1)
		comRelease(&attrs)
	}

	// Bind D3D11 DXGI device manager for hardware MFTs (matched to MFT vendor when multi-GPU).
	if s.info.Hardware {
		if d3d, err := newD3D11VideoCtx(s.info.VendorID); err == nil {
			hr := comCall(s.mft, vtMFTProcessMessage, mftMessageSetD3DManager, d3d.mgr)
			if !hrFailed(hr) {
				s.d3d = d3d
			} else {
				d3d.close()
			}
		}
	}

	// Resolve stream IDs (some HW MFTs return E_NOTIMPL meaning IDs are 0/0).
	var inCnt, outCnt uint32
	if !hrFailed(comCall(s.mft, vtMFTGetStreamCount, uintptr(unsafe.Pointer(&inCnt)), uintptr(unsafe.Pointer(&outCnt)))) && inCnt > 0 && outCnt > 0 {
		var inID, outID uint32
		if !hrFailed(comCall(s.mft, vtMFTGetStreamIDs, 1, uintptr(unsafe.Pointer(&inID)), 1, uintptr(unsafe.Pointer(&outID)))) {
			s.inStreamID, s.outStreamID = inID, outID
		}
	}

	// Configure ICodecAPI low-latency parameters BEFORE SetOutputType/SetInputType (helps NVENC/QSV/SW).
	if capi, err := comQI(s.mft, &iidICodecAPI); err == nil {
		s.codecAPI = capi
		_ = codecAPISetBool(capi, &codecAPIAVLowLatencyMode, true)
		_ = codecAPISetUI4(capi, &codecAPIAVEncMPVDefaultBPictures, 0)
		rcMode := uint32(eAVEncRateControlCBR)
		if s.cfg.UsePeakVBR {
			rcMode = eAVEncRateControlPeakConstrainedVBR
		}
		_ = codecAPISetUI4(capi, &codecAPIAVEncCommonRateControlMode, rcMode)
		_ = codecAPISetUI4(capi, &codecAPIAVEncCommonMeanBitRate, uint32(s.cfg.BitrateBps))
		_ = codecAPISetUI4(capi, &codecAPIAVEncCommonMaxBitRate, uint32(s.cfg.MaxBitrateBps))
		bufBytes := uint32(int64(s.cfg.MaxBitrateBps) * int64(s.cfg.BufferMs) / 8000)
		if bufBytes < 16384 {
			bufBytes = 16384
		}
		_ = codecAPISetUI4(capi, &codecAPIAVEncCommonBufferSize, bufBytes)
		_ = codecAPISetUI4(capi, &codecAPIAVEncMPVGOPSize, uint32(s.cfg.GOPFrames))
		if !s.cfg.DisableCABAC {
			_ = codecAPISetBool(capi, &codecAPIAVEncH264CABACEnable, true)
		}
	}

	// Encoders: SetOutputType (H.264) FIRST, trying Main then Baseline profile.
	var outErr error
	profiles := []uint32{eAVEncH264VProfileMain, eAVEncH264VProfileBase}
	if s.cfg.DisableCABAC {
		profiles = []uint32{eAVEncH264VProfileBase, eAVEncH264VProfileMain}
	}
	for _, prof := range profiles {
		outMT, err := createVideoMediaType(&mfVideoFormatH264, s.cfg.Width, s.cfg.Height, s.cfg.FPS, s.cfg.BitrateBps, true, prof)
		if err != nil {
			outErr = err
			continue
		}
		hr := comCall(s.mft, vtMFTSetOutputType, uintptr(s.outStreamID), outMT, 0)
		comRelease(&outMT)
		if !hrFailed(hr) {
			outErr = nil
			break
		}
		outErr = fmt.Errorf("SetOutputType(profile=%d) %#x", prof, uint32(hr))
	}
	if outErr != nil {
		return outErr
	}

	// SetInputType (NV12 BT.709 limited range).
	inMT, err := createVideoMediaType(&mfVideoFormatNV12, s.cfg.Width, s.cfg.Height, s.cfg.FPS, 0, false, 0)
	if err != nil {
		return err
	}
	hr := comCall(s.mft, vtMFTSetInputType, uintptr(s.inStreamID), inMT, 0)
	comRelease(&inMT)
	if hrFailed(hr) {
		return fmt.Errorf("SetInputType(NV12) %#x", uint32(hr))
	}

	// Re-apply key low-latency CodecAPI knobs after media type negotiation (some drivers reset defaults).
	if s.codecAPI != 0 {
		_ = codecAPISetBool(s.codecAPI, &codecAPIAVLowLatencyMode, true)
		_ = codecAPISetUI4(s.codecAPI, &codecAPIAVEncMPVDefaultBPictures, 0)
		rcMode := uint32(eAVEncRateControlCBR)
		if s.cfg.UsePeakVBR {
			rcMode = eAVEncRateControlPeakConstrainedVBR
		}
		_ = codecAPISetUI4(s.codecAPI, &codecAPIAVEncCommonRateControlMode, rcMode)
		_ = codecAPISetUI4(s.codecAPI, &codecAPIAVEncCommonMeanBitRate, uint32(s.cfg.BitrateBps))
		_ = codecAPISetUI4(s.codecAPI, &codecAPIAVEncCommonMaxBitRate, uint32(s.cfg.MaxBitrateBps))
		bufBytes := uint32(int64(s.cfg.MaxBitrateBps) * int64(s.cfg.BufferMs) / 8000)
		if bufBytes < 16384 {
			bufBytes = 16384
		}
		_ = codecAPISetUI4(s.codecAPI, &codecAPIAVEncCommonBufferSize, bufBytes)
		_ = codecAPISetUI4(s.codecAPI, &codecAPIAVEncMPVGOPSize, uint32(s.cfg.GOPFrames))
	}

	// Seed SPS/PPS cache from MF_MT_MPEG_SEQUENCE_HEADER if provided on output type.
	var curOut uintptr
	if !hrFailed(comCall(s.mft, vtMFTGetOutputCurrentType, uintptr(s.outStreamID), uintptr(unsafe.Pointer(&curOut)))) && curOut != 0 {
		if seqHdr, ok := attrGetBlob(curOut, &mfMTMPEGSequenceHeader); ok {
			s.params.Seed(seqHdr)
		}
		comRelease(&curOut)
	}

	var osi mftOutputStreamInfo
	if !hrFailed(comCall(s.mft, vtMFTGetOutputStreamInfo, uintptr(s.outStreamID), uintptr(unsafe.Pointer(&osi)))) {
		s.outProvides = (osi.Flags & (mftOutputStreamProvidesSamples | mftOutputStreamCanProvideSamples)) != 0
		s.outBufSize = osi.Size
		if s.outBufSize < 1<<20 {
			s.outBufSize = 1 << 20
		}
	} else {
		s.outBufSize = 1 << 20
	}

	if hr := comCall(s.mft, vtMFTProcessMessage, mftMessageNotifyBeginStreaming, 0); hrFailed(hr) {
		return fmt.Errorf("NotifyBeginStreaming %#x", uint32(hr))
	}
	if hr := comCall(s.mft, vtMFTProcessMessage, mftMessageNotifyStartOfStream, 0); hrFailed(hr) {
		return fmt.Errorf("NotifyStartOfStream %#x", uint32(hr))
	}
	return nil
}

func (s *mfEncoderState) loop(reqCh <-chan encReq) {
	for req := range reqCh {
		switch req.kind {
		case encReqClose:
			req.resp <- encResp{}
			return
		case encReqBitrate:
			if s.codecAPI != 0 && req.bitrate > 0 {
				peakMul := 1.2
				if s.cfg.UsePeakVBR {
					peakMul = 1.35
				}
				maxBR := uint32(float64(req.bitrate) * peakMul)
				err := codecAPISetUI4(s.codecAPI, &codecAPIAVEncCommonMeanBitRate, uint32(req.bitrate))
				_ = codecAPISetUI4(s.codecAPI, &codecAPIAVEncCommonMaxBitRate, maxBR)
				bufBytes := uint32(int64(maxBR) * int64(s.cfg.BufferMs) / 8000)
				if bufBytes < 16384 {
					bufBytes = 16384
				}
				_ = codecAPISetUI4(s.codecAPI, &codecAPIAVEncCommonBufferSize, bufBytes)
				req.resp <- encResp{err: err}
			} else {
				req.resp <- encResp{}
			}
		case encReqEncode:
			pkt, err := s.encodeFrame(req.frame, req.forceIDR)
			req.resp <- encResp{pkt: pkt, err: err}
		}
	}
}

func (s *mfEncoderState) buildInputSample(frame *NV12Frame) (uintptr, int64, error) {
	w, h := s.cfg.Width, s.cfg.Height
	uvH := h / 2
	total := uint32(w * (h + uvH))

	var buf uintptr
	hr, _, _ := procMFCreateMemoryBuffer.Call(uintptr(total), uintptr(unsafe.Pointer(&buf)))
	if hrFailed(hr) || buf == 0 {
		return 0, 0, fmt.Errorf("MFCreateMemoryBuffer %#x", uint32(hr))
	}
	var ptr uintptr
	var maxLen, curLen uint32
	if hr := comCall(buf, vtBufLock, uintptr(unsafe.Pointer(&ptr)), uintptr(unsafe.Pointer(&maxLen)), uintptr(unsafe.Pointer(&curLen))); hrFailed(hr) {
		comRelease(&buf)
		return 0, 0, fmt.Errorf("IMFMediaBuffer::Lock %#x", uint32(hr))
	}
	dst := unsafe.Slice((*byte)(ptrFromUintptr(ptr)), int(total))
	copyW := min(w, frame.Width)
	copyH := min(h, frame.Height)
	for y := 0; y < copyH; y++ {
		copy(dst[y*w:y*w+copyW], frame.Y[y*frame.YStride:y*frame.YStride+copyW])
	}
	uvDst := dst[w*h:]
	copyUVH := min(uvH, frame.Height/2)
	for y := 0; y < copyUVH; y++ {
		copy(uvDst[y*w:y*w+copyW], frame.UV[y*frame.UVStride:y*frame.UVStride+copyW])
	}
	comCall(buf, vtBufUnlock)
	comCall(buf, vtBufSetCurrentLength, uintptr(total))

	var sample uintptr
	hr, _, _ = procMFCreateSample.Call(uintptr(unsafe.Pointer(&sample)))
	if hrFailed(hr) || sample == 0 {
		comRelease(&buf)
		return 0, 0, fmt.Errorf("MFCreateSample %#x", uint32(hr))
	}
	if hr := comCall(sample, vtSampleAddBuffer, buf); hrFailed(hr) {
		comRelease(&buf)
		comRelease(&sample)
		return 0, 0, fmt.Errorf("AddBuffer %#x", uint32(hr))
	}
	comRelease(&buf)

	ts := s.frameIdx * s.frameDurHNS
	s.frameIdx++
	comCall(sample, vtSampleSetTime, uintptr(ts))
	comCall(sample, vtSampleSetDuration, uintptr(s.frameDurHNS))
	return sample, ts, nil
}

func (s *mfEncoderState) pullOutput() ([]byte, error) {
	var outBuf mftOutputDataBuffer
	outBuf.StreamID = s.outStreamID
	var allocSample uintptr
	if !s.outProvides {
		var buf uintptr
		hr, _, _ := procMFCreateMemoryBuffer.Call(uintptr(s.outBufSize), uintptr(unsafe.Pointer(&buf)))
		if hrFailed(hr) || buf == 0 {
			return nil, fmt.Errorf("output MFCreateMemoryBuffer %#x", uint32(hr))
		}
		hr, _, _ = procMFCreateSample.Call(uintptr(unsafe.Pointer(&allocSample)))
		if hrFailed(hr) || allocSample == 0 {
			comRelease(&buf)
			return nil, fmt.Errorf("output MFCreateSample %#x", uint32(hr))
		}
		comCall(allocSample, vtSampleAddBuffer, buf)
		comRelease(&buf)
		outBuf.Sample = allocSample
	}
	defer func() {
		if allocSample != 0 {
			comRelease(&allocSample)
		}
	}()

	var status uint32
	hr := comCall(s.mft, vtMFTProcessOutput, 0, 1, uintptr(unsafe.Pointer(&outBuf)), uintptr(unsafe.Pointer(&status)))
	if outBuf.Events != 0 {
		comRelease(&outBuf.Events)
	}
	if uint32(hr) == mfETransformNeedMore {
		return nil, nil
	}
	if uint32(hr) == mfETransformStreamChange {
		return nil, nil
	}
	if hrFailed(hr) {
		if s.outProvides && outBuf.Sample != 0 {
			comRelease(&outBuf.Sample)
		}
		return nil, fmt.Errorf("ProcessOutput %#x", uint32(hr))
	}

	sample := outBuf.Sample
	if sample == 0 {
		return nil, nil
	}
	if s.outProvides {
		defer comRelease(&sample)
	}

	var buf uintptr
	if hr := comCall(sample, vtSampleConvertContig, uintptr(unsafe.Pointer(&buf))); hrFailed(hr) || buf == 0 {
		return nil, fmt.Errorf("ConvertToContiguousBuffer %#x", uint32(hr))
	}
	defer comRelease(&buf)

	var ptr uintptr
	var maxLen, curLen uint32
	if hr := comCall(buf, vtBufLock, uintptr(unsafe.Pointer(&ptr)), uintptr(unsafe.Pointer(&maxLen)), uintptr(unsafe.Pointer(&curLen))); hrFailed(hr) {
		return nil, fmt.Errorf("output Lock %#x", uint32(hr))
	}
	var out []byte
	if curLen > 0 && ptr != 0 {
		out = make([]byte, curLen)
		copy(out, unsafe.Slice((*byte)(ptrFromUintptr(ptr)), int(curLen)))
	}
	comCall(buf, vtBufUnlock)
	return out, nil
}

func (s *mfEncoderState) encodeFrame(frame *NV12Frame, forceIDR bool) (*EncodedPacket, error) {
	if forceIDR && s.codecAPI != 0 {
		_ = codecAPISetUI4(s.codecAPI, &codecAPIAVEncVideoForceKeyFrame, 1)
	}
	sample, ts, err := s.buildInputSample(frame)
	if err != nil {
		return nil, err
	}
	defer comRelease(&sample)

	start := time.Now()
	var raw []byte

	if s.info.Async && s.meg != 0 {
		// Async hardware MFT: pump IMFMediaEventGenerator until input accepted & output emitted.
		fed := false
		deadline := start.Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if !fed && s.needInputQ > 0 {
				s.needInputQ--
				if hr := comCall(s.mft, vtMFTProcessInput, uintptr(s.inStreamID), sample, 0); hrFailed(hr) {
					if uint32(hr) != mfENotAccepting {
						return nil, fmt.Errorf("async ProcessInput %#x", uint32(hr))
					}
				} else {
					fed = true
				}
			}

			var ev uintptr
			hr := comCall(s.meg, vtMEGGetEvent, mfEventFlagNoWait, uintptr(unsafe.Pointer(&ev)))
			if uint32(hr) == mfENoEventsAvailable {
				if fed && len(raw) > 0 {
					break
				}
				time.Sleep(500 * time.Microsecond)
				continue
			}
			if hrFailed(hr) || ev == 0 {
				return nil, fmt.Errorf("GetEvent %#x", uint32(hr))
			}
			var evType uint32
			comCall(ev, vtEventGetType, uintptr(unsafe.Pointer(&evType)))
			comRelease(&ev)

			switch evType {
			case meTransformNeedInput:
				if !fed {
					if hr := comCall(s.mft, vtMFTProcessInput, uintptr(s.inStreamID), sample, 0); hrFailed(hr) {
						return nil, fmt.Errorf("async ProcessInput %#x", uint32(hr))
					}
					fed = true
				} else {
					s.needInputQ++
					goto doneAsync
				}
			case meTransformHaveOutput:
				chunk, err := s.pullOutput()
				if err != nil {
					return nil, err
				}
				if len(chunk) > 0 {
					raw = append(raw, chunk...)
					if fed {
						goto doneAsync
					}
				}
			}
		}
		if !fed {
			return nil, fmt.Errorf("screenshare: async hardware encoder timed out waiting for METransformNeedInput (d3dBound=%v)", s.d3d != nil)
		}
	doneAsync:
	} else {
		// Synchronous MFT (CMSH264EncoderMFT or sync HW MFT).
		if hr := comCall(s.mft, vtMFTProcessInput, uintptr(s.inStreamID), sample, 0); hrFailed(hr) {
			return nil, fmt.Errorf("ProcessInput %#x", uint32(hr))
		}
		for {
			chunk, err := s.pullOutput()
			if err != nil {
				return nil, err
			}
			if len(chunk) == 0 {
				break
			}
			raw = append(raw, chunk...)
		}
	}

	encDur := time.Since(start)
	if len(raw) == 0 {
		return nil, nil
	}
	norm, isKey, hasParams, rawHadParams := s.params.Normalize(raw)
	if len(norm) == 0 {
		return nil, nil
	}
	return &EncodedPacket{
		Data:         norm,
		TimestampHNS: ts,
		IsKeyFrame:   isKey,
		HasParamSets: hasParams,
		RawHadParams: rawHadParams,
		EncodeDur:    encDur,
	}, nil
}

func (s *mfEncoderState) close() {
	if s.mft != 0 {
		_ = comCall(s.mft, vtMFTProcessMessage, mftMessageNotifyEndOfStream, 0)
		_ = comCall(s.mft, vtMFTProcessMessage, mftMessageNotifyEndStreaming, 0)
	}
	comRelease(&s.sampleScratch)
	comRelease(&s.meg)
	comRelease(&s.codecAPI)
	comRelease(&s.mft)
	if s.activate != 0 {
		comCall(s.activate, vtShutdownObject)
		comRelease(&s.activate)
	}
	s.d3d.close()
}
