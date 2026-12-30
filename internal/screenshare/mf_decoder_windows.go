//go:build windows && (amd64 || arm64)

package screenshare

import (
	"encoding/binary"
	"fmt"
	"runtime"
	"time"
	"unsafe"
)

type decReq struct {
	data   []byte
	tsHNS  int64
	drain  bool
	close  bool
	resp   chan decResp
}

type decResp struct {
	frames []*DecodedFrame
	info   DecoderBackendInfo
	err    error
}

// MFDecoder runs CMSH264DecoderMFT on a dedicated MTA OS thread with strict HW vs SW isolation.
type MFDecoder struct {
	reqCh chan decReq
	done  chan struct{}
	info  DecoderBackendInfo
}

// NewMFDecoder creates a CMSH264DecoderMFT in Hardware (D3D11VA), Software (pure CPU, no D3D manager,
// CODECAPI_AVDecVideoAcceleration_H264=0), or Auto mode (tries HW, silently falls back to SW).
func NewMFDecoder(mode DecodeMode, width, height int) (*MFDecoder, error) {
	reqCh := make(chan decReq, 4)
	done := make(chan struct{})
	ready := make(chan struct {
		info DecoderBackendInfo
		err  error
	}, 1)

	go func() {
		defer close(done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		needUninit, err := comInitMTA()
		if err != nil {
			ready <- struct {
				info DecoderBackendInfo
				err  error
			}{err: err}
			return
		}
		if needUninit {
			defer procCoUninitialize.Call()
		}
		if err := mfAcquire(); err != nil {
			ready <- struct {
				info DecoderBackendInfo
				err  error
			}{err: err}
			return
		}
		defer mfRelease()

		st, err := initMFDecoderState(mode, width, height)
		if err != nil {
			ready <- struct {
				info DecoderBackendInfo
				err  error
			}{err: err}
			return
		}
		defer st.close()

		ready <- struct {
			info DecoderBackendInfo
			err  error
		}{info: st.info}

		st.loop(reqCh)
	}()

	res := <-ready
	if res.err != nil {
		<-done
		return nil, res.err
	}
	return &MFDecoder{
		reqCh: reqCh,
		done:  done,
		info:  res.info,
	}, nil
}

// Info returns the latest decoder diagnostics snapshot.
func (d *MFDecoder) Info() DecoderBackendInfo {
	resp := make(chan decResp, 1)
	select {
	case d.reqCh <- decReq{resp: resp}:
		r := <-resp
		return r.info
	case <-d.done:
		return d.info
	}
}

// Decode feeds one Annex-B access unit and returns any immediately decoded NV12 frames.
func (d *MFDecoder) Decode(annexB []byte, tsHNS int64) ([]*DecodedFrame, error) {
	resp := make(chan decResp, 1)
	d.reqCh <- decReq{data: annexB, tsHNS: tsHNS, resp: resp}
	r := <-resp
	d.info = r.info
	return r.frames, r.err
}

// Drain flushes buffered frames from the decoder.
func (d *MFDecoder) Drain() ([]*DecodedFrame, error) {
	resp := make(chan decResp, 1)
	d.reqCh <- decReq{drain: true, resp: resp}
	r := <-resp
	d.info = r.info
	return r.frames, r.err
}

// Close shuts down the decoder MTA thread and releases all COM/D3D11 resources.
func (d *MFDecoder) Close() error {
	resp := make(chan decResp, 1)
	select {
	case d.reqCh <- decReq{close: true, resp: resp}:
		<-resp
	case <-d.done:
	}
	<-d.done
	return nil
}

type mfDecoderState struct {
	info        DecoderBackendInfo
	mft         uintptr
	codecAPI    uintptr
	d3d         *d3d11VideoCtx
	staging     uintptr
	stagingW    uint32
	stagingH    uint32
	outProvides bool
	outBufSize  uint32
	codedW      int
	codedH      int
	cropX       int
	cropY       int
	visW        int
	visH        int
	defStride   int
}

func initMFDecoderState(mode DecodeMode, width, height int) (*mfDecoderState, error) {
	if mode == DecodeModeSoftware {
		return createDecoderInstance(false, mode, width, height)
	}
	st, err := createDecoderInstance(true, mode, width, height)
	if err == nil {
		return st, nil
	}
	if mode == DecodeModeHardware {
		return nil, err
	}
	return createDecoderInstance(false, mode, width, height)
}

func createDecoderInstance(useHW bool, reqMode DecodeMode, width, height int) (*mfDecoderState, error) {
	var mft uintptr
	hr, _, _ := procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidCMSH264DecoderMFT)),
		0,
		clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIMFTransform)),
		uintptr(unsafe.Pointer(&mft)),
	)
	if hrFailed(hr) || mft == 0 {
		if uint32(hr) == regdbEClassNotReg {
			return nil, fmt.Errorf("%w: CMSH264DecoderMFT not registered (REGDB_E_CLASSNOTREG)", ErrMediaFoundationMissing)
		}
		return nil, fmt.Errorf("screenshare: CoCreateInstance(CMSH264DecoderMFT): %#x", uint32(hr))
	}

	st := &mfDecoderState{
		mft: mft,
		info: DecoderBackendInfo{
			RequestedMode: reqMode.String(),
			ActiveBackend: "sw",
		},
		codedW: width,
		codedH: height,
		visW:   width,
		visH:   height,
	}

	// Query attributes for MF_SA_D3D11_AWARE and set low latency.
	var attrs uintptr
	if !hrFailed(comCall(mft, vtMFTGetAttributes, uintptr(unsafe.Pointer(&attrs)))) && attrs != 0 {
		if v, ok := attrGetUINT32(attrs, &mfSAD3D11Aware); ok && v != 0 {
			st.info.D3D11Aware = true
		}
		_ = attrSetUINT32(attrs, &mfLowLatency, 1)
		comRelease(&attrs)
	}

	// Configure ICodecAPI strictly separating HW vs SW.
	if capi, err := comQI(mft, &iidICodecAPI); err == nil {
		st.codecAPI = capi
		_ = codecAPISetBool(capi, &codecAPIAVLowLatencyMode, true)
		if useHW {
			if err := codecAPISetUI4(capi, &codecAPIAVDecVideoAccelH264, 1); err == nil {
				st.info.H264AccelFlagSet = true
				st.info.H264AccelFlagVal = 1
			}
		} else {
			// Explicitly disable H.264 DXVA/D3D11VA hardware acceleration in software mode.
			if err := codecAPISetUI4(capi, &codecAPIAVDecVideoAccelH264, 0); err == nil {
				st.info.H264AccelFlagSet = true
				st.info.H264AccelFlagVal = 0
			}
		}
	}

	if useHW {
		if !st.info.D3D11Aware {
			st.close()
			return nil, fmt.Errorf("%w: CMSH264DecoderMFT reports MF_SA_D3D11_AWARE=0", ErrHardwareUnavailable)
		}
		d3d, err := newD3D11VideoCtx(0) // Primary display adapter (same GPU as monitor/renderer)
		if err != nil {
			st.close()
			return nil, err
		}
		hr := comCall(mft, vtMFTProcessMessage, mftMessageSetD3DManager, d3d.mgr)
		if hrFailed(hr) {
			d3d.close()
			st.close()
			return nil, fmt.Errorf("%w: MFT_MESSAGE_SET_D3D_MANAGER %#x", ErrHardwareUnavailable, uint32(hr))
		}
		st.d3d = d3d
		st.info.D3DManagerBound = true
		st.info.ActiveBackend = "hw_d3d11va"
		st.info.AdapterDesc = d3d.adapter
	}

	// Decoders: SetInputType (H.264) FIRST.
	inMT, err := createVideoMediaType(&mfVideoFormatH264, width, height, 0, 0, true, 0)
	if err != nil {
		st.close()
		return nil, err
	}
	hr = comCall(mft, vtMFTSetInputType, 0, inMT, 0)
	comRelease(&inMT)
	if hrFailed(hr) {
		st.close()
		return nil, fmt.Errorf("decoder SetInputType(H264) %#x", uint32(hr))
	}

	if err := st.selectNV12Output(); err != nil {
		st.close()
		return nil, err
	}

	_ = comCall(mft, vtMFTProcessMessage, mftMessageNotifyBeginStreaming, 0)
	_ = comCall(mft, vtMFTProcessMessage, mftMessageNotifyStartOfStream, 0)
	return st, nil
}

func (s *mfDecoderState) selectNV12Output() error {
	for idx := uintptr(0); ; idx++ {
		var mt uintptr
		hr := comCall(s.mft, vtMFTGetOutputAvailType, 0, idx, uintptr(unsafe.Pointer(&mt)))
		if uint32(hr) == mfENoMoreTypes || hrFailed(hr) || mt == 0 {
			break
		}
		sub, ok := attrGetGUID(mt, &mfMTSubtype)
		if ok && sub == mfVideoFormatNV12 {
			hr2 := comCall(s.mft, vtMFTSetOutputType, 0, mt, 0)
			if !hrFailed(hr2) {
				s.readOutputGeometry(mt)
				comRelease(&mt)
				s.updateOutputStreamInfo()
				return nil
			}
		}
		comRelease(&mt)
	}
	// Fallback explicit NV12 output media type.
	mt, err := createVideoMediaType(&mfVideoFormatNV12, s.codedW, s.codedH, 0, 0, false, 0)
	if err != nil {
		return err
	}
	defer comRelease(&mt)
	if hr := comCall(s.mft, vtMFTSetOutputType, 0, mt, 0); hrFailed(hr) {
		return fmt.Errorf("decoder SetOutputType(NV12) %#x", uint32(hr))
	}
	s.readOutputGeometry(mt)
	s.updateOutputStreamInfo()
	return nil
}

func (s *mfDecoderState) readOutputGeometry(mt uintptr) {
	if fs, ok := attrGetUINT64(mt, &mfMTFrameSize); ok {
		cw, ch := unpackUINT32Pair(fs)
		if cw > 0 && ch > 0 {
			s.codedW, s.codedH = int(cw), int(ch)
		}
	}
	// Default visible rect = coded rect, then apply MINIMUM_DISPLAY_APERTURE or GEOMETRIC_APERTURE.
	s.cropX, s.cropY, s.visW, s.visH = 0, 0, s.codedW, s.codedH
	for _, key := range []*guid{&mfMTMinimumDisplayAperture, &mfMTGeometricAperture} {
		if blob, ok := attrGetBlob(mt, key); ok && len(blob) >= 16 {
			ox := int(int16(binary.LittleEndian.Uint16(blob[2:4])))
			oy := int(int16(binary.LittleEndian.Uint16(blob[6:8])))
			aw := int(int32(binary.LittleEndian.Uint32(blob[8:12])))
			ah := int(int32(binary.LittleEndian.Uint32(blob[12:16])))
			if aw > 0 && ah > 0 && ox >= 0 && oy >= 0 && ox+aw <= s.codedW && oy+ah <= s.codedH {
				s.cropX, s.cropY, s.visW, s.visH = ox, oy, aw, ah
				break
			}
		}
	}
	if strideU32, ok := attrGetUINT32(mt, &mfMTDefaultStride); ok {
		stride := int(int32(strideU32))
		if stride < 0 {
			stride = -stride
		}
		if stride > 0 {
			s.defStride = stride
		}
	}
	if s.defStride == 0 {
		s.defStride = s.codedW
	}
	if s.codedW > MaxAllowedWidth || s.codedH > MaxAllowedHeight || s.visW > MaxAllowedWidth || s.visH > MaxAllowedHeight {
		s.info.CodedWidth = s.codedW
		s.info.CodedHeight = s.codedH
		s.info.VisibleWidth = s.visW
		s.info.VisibleHeight = s.visH
		return
	}
	s.info.CodedWidth = s.codedW
	s.info.CodedHeight = s.codedH
	s.info.CropX = s.cropX
	s.info.CropY = s.cropY
	s.info.VisibleWidth = s.visW
	s.info.VisibleHeight = s.visH
	s.info.Stride = s.defStride
}

func (s *mfDecoderState) updateOutputStreamInfo() {
	var osi mftOutputStreamInfo
	if !hrFailed(comCall(s.mft, vtMFTGetOutputStreamInfo, 0, uintptr(unsafe.Pointer(&osi)))) {
		s.outProvides = (osi.Flags & (mftOutputStreamProvidesSamples | mftOutputStreamCanProvideSamples)) != 0
		s.outBufSize = osi.Size
	}
	if s.outBufSize == 0 {
		w := max(s.codedW, 1920)
		h := max(s.codedH, 1088)
		s.outBufSize = uint32(w * h * 3 / 2)
	}
}

func (s *mfDecoderState) loop(reqCh <-chan decReq) {
	for req := range reqCh {
		if req.close {
			req.resp <- decResp{info: s.info}
			return
		}
		if req.drain {
			frames, err := s.drain()
			req.resp <- decResp{frames: frames, info: s.info, err: err}
			continue
		}
		if len(req.data) == 0 {
			req.resp <- decResp{info: s.info}
			continue
		}
		frames, err := s.decodeUnit(req.data, req.tsHNS)
		req.resp <- decResp{frames: frames, info: s.info, err: err}
	}
}

func (s *mfDecoderState) decodeUnit(annexB []byte, tsHNS int64) ([]*DecodedFrame, error) {
	start := time.Now()
	var buf uintptr
	hr, _, _ := procMFCreateMemoryBuffer.Call(uintptr(len(annexB)), uintptr(unsafe.Pointer(&buf)))
	if hrFailed(hr) || buf == 0 {
		return nil, fmt.Errorf("decoder MFCreateMemoryBuffer %#x", uint32(hr))
	}
	var ptr uintptr
	var maxLen, curLen uint32
	if hr := comCall(buf, vtBufLock, uintptr(unsafe.Pointer(&ptr)), uintptr(unsafe.Pointer(&maxLen)), uintptr(unsafe.Pointer(&curLen))); hrFailed(hr) {
		comRelease(&buf)
		return nil, fmt.Errorf("decoder buffer Lock %#x", uint32(hr))
	}
	copy(unsafe.Slice((*byte)(ptrFromUintptr(ptr)), len(annexB)), annexB)
	comCall(buf, vtBufUnlock)
	comCall(buf, vtBufSetCurrentLength, uintptr(len(annexB)))

	var sample uintptr
	hr, _, _ = procMFCreateSample.Call(uintptr(unsafe.Pointer(&sample)))
	if hrFailed(hr) || sample == 0 {
		comRelease(&buf)
		return nil, fmt.Errorf("decoder MFCreateSample %#x", uint32(hr))
	}
	comCall(sample, vtSampleAddBuffer, buf)
	comRelease(&buf)
	comCall(sample, vtSampleSetTime, uintptr(tsHNS))
	defer comRelease(&sample)

	if hr := comCall(s.mft, vtMFTProcessInput, 0, sample, 0); hrFailed(hr) {
		if uint32(hr) != mfENotAccepting {
			return nil, fmt.Errorf("decoder ProcessInput %#x", uint32(hr))
		}
	}
	return s.collectOutputs(start)
}

func (s *mfDecoderState) drain() ([]*DecodedFrame, error) {
	_ = comCall(s.mft, vtMFTProcessMessage, mftMessageCommandDrain, 0)
	return s.collectOutputs(time.Now())
}

func (s *mfDecoderState) collectOutputs(start time.Time) ([]*DecodedFrame, error) {
	var out []*DecodedFrame
	for {
		var outBuf mftOutputDataBuffer
		var allocSample uintptr
		if !s.outProvides {
			var buf uintptr
			hr, _, _ := procMFCreateMemoryBuffer.Call(uintptr(s.outBufSize), uintptr(unsafe.Pointer(&buf)))
			if hrFailed(hr) || buf == 0 {
				return out, fmt.Errorf("decoder output MFCreateMemoryBuffer %#x", uint32(hr))
			}
			hr, _, _ = procMFCreateSample.Call(uintptr(unsafe.Pointer(&allocSample)))
			if hrFailed(hr) || allocSample == 0 {
				comRelease(&buf)
				return out, fmt.Errorf("decoder output MFCreateSample %#x", uint32(hr))
			}
			comCall(allocSample, vtSampleAddBuffer, buf)
			comRelease(&buf)
			outBuf.Sample = allocSample
		}

		var status uint32
		hr := comCall(s.mft, vtMFTProcessOutput, 0, 1, uintptr(unsafe.Pointer(&outBuf)), uintptr(unsafe.Pointer(&status)))
		if outBuf.Events != 0 {
			comRelease(&outBuf.Events)
		}
		if uint32(hr) == mfETransformStreamChange || outBuf.Status&mftOutputDataBufFormatChange != 0 {
			if allocSample != 0 {
				comRelease(&allocSample)
			} else if outBuf.Sample != 0 {
				comRelease(&outBuf.Sample)
			}
			s.info.StreamChanges++
			if err := s.selectNV12Output(); err != nil {
				return out, err
			}
			continue
		}
		if uint32(hr) == mfETransformNeedMore {
			if allocSample != 0 {
				comRelease(&allocSample)
			} else if outBuf.Sample != 0 {
				comRelease(&outBuf.Sample)
			}
			break
		}
		if hrFailed(hr) {
			if allocSample != 0 {
				comRelease(&allocSample)
			} else if outBuf.Sample != 0 {
				comRelease(&outBuf.Sample)
			}
			return out, fmt.Errorf("decoder ProcessOutput %#x", uint32(hr))
		}

		sample := outBuf.Sample
		frame, isDXGI, err := s.extractNV12(sample)
		if allocSample != 0 {
			comRelease(&allocSample)
		} else if sample != 0 {
			comRelease(&sample)
		}
		if err != nil {
			return out, err
		}
		if frame != nil {
			out = append(out, &DecodedFrame{
				Frame:     frame,
				IsDXGI:    isDXGI,
				DecodeDur: time.Since(start),
			})
			start = time.Now()
		}
	}
	return out, nil
}

func (s *mfDecoderState) extractNV12(sample uintptr) (*NV12Frame, bool, error) {
	if sample == 0 {
		return nil, false, nil
	}
	var buf uintptr
	if hr := comCall(sample, vtSampleGetBufferByIdx, 0, uintptr(unsafe.Pointer(&buf))); hrFailed(hr) || buf == 0 {
		return nil, false, fmt.Errorf("decoder GetBufferByIndex %#x", uint32(hr))
	}
	defer comRelease(&buf)

	// Path A: D3D11VA hardware output via IMFDXGIBuffer -> staging copy.
	if s.d3d != nil {
		if dxgiBuf, err := comQI(buf, &iidIMFDXGIBuffer); err == nil {
			defer comRelease(&dxgiBuf)
			var tex uintptr
			if hr := comCall(dxgiBuf, vtDXGIBufGetResource, uintptr(unsafe.Pointer(&iidID3D11Texture2D)), uintptr(unsafe.Pointer(&tex))); !hrFailed(hr) && tex != 0 {
				defer comRelease(&tex)
				var subIdx uint32
				comCall(dxgiBuf, vtDXGIBufGetSubresource, uintptr(unsafe.Pointer(&subIdx)))
				frame, err := s.copyFromDXGITexture(tex, subIdx)
				if err != nil {
					return nil, true, err
				}
				s.info.DXGIOutputFrames++
				return frame, true, nil
			}
		}
	}

	// Path B: System memory NV12 via IMF2DBuffer::Lock2D or IMFMediaBuffer::Lock.
	frame, err := s.copyFromSysMemBuffer(buf)
	if err != nil {
		return nil, false, err
	}
	s.info.SysMemOutputFrames++
	return frame, false, nil
}

func (s *mfDecoderState) copyFromDXGITexture(tex uintptr, subIdx uint32) (*NV12Frame, error) {
	var desc d3d11Texture2DDesc
	comCall(tex, vtD3D11Tex2DGetDesc, uintptr(unsafe.Pointer(&desc)))
	if desc.Width == 0 || desc.Height == 0 {
		return nil, fmt.Errorf("invalid DXGI texture size %dx%d", desc.Width, desc.Height)
	}
	if s.staging == 0 || s.stagingW != desc.Width || s.stagingH != desc.Height {
		comRelease(&s.staging)
		sd := d3d11Texture2DDesc{
			Width:          desc.Width,
			Height:         desc.Height,
			MipLevels:      1,
			ArraySize:      1,
			Format:         dxgiFormatNV12,
			SampleCount:    1,
			Usage:          d3d11UsageStaging,
			CPUAccessFlags: d3d11CPUAccessRead,
		}
		if hr := comCall(s.d3d.device, vtD3D11DeviceCreateTexture2D, uintptr(unsafe.Pointer(&sd)), 0, uintptr(unsafe.Pointer(&s.staging))); hrFailed(hr) || s.staging == 0 {
			return nil, fmt.Errorf("CreateTexture2D(staging NV12) %#x", uint32(hr))
		}
		s.stagingW, s.stagingH = desc.Width, desc.Height
	}

	box := d3d11Box{Left: 0, Top: 0, Front: 0, Right: desc.Width, Bottom: desc.Height, Back: 1}
	comCall(s.d3d.ctx, vtD3D11CtxCopySubregion, s.staging, 0, 0, 0, 0, tex, uintptr(subIdx), uintptr(unsafe.Pointer(&box)))

	var m d3d11MappedSubresource
	if hr := comCall(s.d3d.ctx, vtD3D11CtxMap, s.staging, 0, d3d11MapRead, 0, uintptr(unsafe.Pointer(&m))); hrFailed(hr) {
		return nil, fmt.Errorf("staging Map %#x", uint32(hr))
	}
	defer comCall(s.d3d.ctx, vtD3D11CtxUnmap, s.staging, 0)

	pitch := int(m.RowPitch)
	codedH := int(desc.Height)
	if codedH <= 0 || pitch <= 0 {
		return nil, fmt.Errorf("bad staging layout pitch=%d h=%d", pitch, codedH)
	}
	s.info.Stride = pitch
	rawLen := pitch * (codedH + codedH/2)
	src := unsafe.Slice((*byte)(ptrFromUintptr(m.Data)), rawLen)
	return s.cropNV12(src, pitch, int(desc.Width), codedH), nil
}

func (s *mfDecoderState) copyFromSysMemBuffer(buf uintptr) (*NV12Frame, error) {
	if buf2d, err := comQI(buf, &iidIMF2DBuffer); err == nil {
		defer comRelease(&buf2d)
		var scan0 uintptr
		var pitch int32
		if hr := comCall(buf2d, vt2DBufLock2D, uintptr(unsafe.Pointer(&scan0)), uintptr(unsafe.Pointer(&pitch))); !hrFailed(hr) && scan0 != 0 {
			defer comCall(buf2d, vt2DBufUnlock2D)
			absPitch := int(pitch)
			if absPitch < 0 {
				absPitch = -absPitch
			}
			s.info.Stride = absPitch
			codedH := max(s.codedH, s.visH)
			src := unsafe.Slice((*byte)(ptrFromUintptr(scan0)), absPitch*(codedH+codedH/2))
			return s.cropNV12(src, absPitch, s.codedW, codedH), nil
		}
	}

	var ptr uintptr
	var maxLen, curLen uint32
	if hr := comCall(buf, vtBufLock, uintptr(unsafe.Pointer(&ptr)), uintptr(unsafe.Pointer(&maxLen)), uintptr(unsafe.Pointer(&curLen))); hrFailed(hr) {
		return nil, fmt.Errorf("decoder sysmem Lock %#x", uint32(hr))
	}
	defer comCall(buf, vtBufUnlock)

	stride := s.defStride
	if stride <= 0 {
		stride = s.codedW
	}
	s.info.Stride = stride
	codedH := s.codedH
	if curLen > 0 && stride > 0 {
		inferredH := int(curLen) * 2 / (3 * stride)
		if inferredH > codedH {
			codedH = inferredH
		}
	}
	src := unsafe.Slice((*byte)(ptrFromUintptr(ptr)), int(curLen))
	return s.cropNV12(src, stride, s.codedW, codedH), nil
}

func (s *mfDecoderState) cropNV12(src []byte, stride, codedW, codedH int) *NV12Frame {
	visW := s.visW
	visH := s.visH
	cropX := s.cropX
	cropY := s.cropY
	if visW <= 0 || visW > codedW {
		visW = codedW
	}
	if visH <= 0 || visH > codedH {
		visH = codedH
	}
	// Safety cap against malformed stream dimensions.
	if visW > 3840 {
		visW = 3840
	}
	if visH > 2160 {
		visH = 2160
	}
	visW &^= 1
	visH &^= 1
	cropX &^= 1
	cropY &^= 1

	out := &NV12Frame{}
	out.Ensure(visW, visH)

	for y := 0; y < visH; y++ {
		off := (cropY+y)*stride + cropX
		if off+visW > len(src) {
			break
		}
		copy(out.Y[y*out.YStride:y*out.YStride+visW], src[off:off+visW])
	}
	// Critical: UV plane starts at stride * codedHeight (NOT visibleHeight!) to prevent bottom green border.
	uvBase := stride * codedH
	uvH := visH / 2
	cropUVY := cropY / 2
	for y := 0; y < uvH; y++ {
		off := uvBase + (cropUVY+y)*stride + cropX
		if off+visW > len(src) {
			break
		}
		copy(out.UV[y*out.UVStride:y*out.UVStride+visW], src[off:off+visW])
	}
	return out
}

func (s *mfDecoderState) close() {
	if s.mft != 0 {
		_ = comCall(s.mft, vtMFTProcessMessage, mftMessageNotifyEndOfStream, 0)
		_ = comCall(s.mft, vtMFTProcessMessage, mftMessageNotifyEndStreaming, 0)
	}
	comRelease(&s.staging)
	comRelease(&s.codecAPI)
	comRelease(&s.mft)
	s.d3d.close()
}
