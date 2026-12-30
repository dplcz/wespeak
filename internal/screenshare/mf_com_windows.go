//go:build windows && (amd64 || arm64)

package screenshare

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

// Verified Windows Media Foundation, CodecAPI, D3D11, and DXGI GUIDs.
var (
	// CLSIDs
	clsidCMSH264EncoderMFT = guid{0x6ca50344, 0x051a, 0x4ded, [8]byte{0x97, 0x79, 0xa4, 0x33, 0x05, 0x16, 0x5e, 0x35}}
	clsidCMSH264DecoderMFT = guid{0x62ce7e72, 0x4c71, 0x4d20, [8]byte{0xb1, 0x5d, 0x45, 0x28, 0x31, 0xa8, 0x7d, 0x9d}}

	// Categories
	mftCategoryVideoEncoder = guid{0xf79eac7d, 0xe545, 0x4387, [8]byte{0xbd, 0xee, 0xd6, 0x47, 0xd7, 0xbd, 0xe4, 0x2a}}

	// IIDs
	iidIMFTransform           = guid{0xbf94c121, 0x5b05, 0x4e6f, [8]byte{0x80, 0x00, 0xba, 0x59, 0x89, 0x61, 0x41, 0x4d}}
	iidIMFActivate            = guid{0x7fee9e9a, 0x4a89, 0x47a6, [8]byte{0x89, 0x9c, 0xb6, 0xa5, 0x3a, 0x70, 0xfb, 0x67}}
	iidIMFMediaEventGenerator = guid{0x2cd0bd52, 0xbcd5, 0x4b89, [8]byte{0xb6, 0x2c, 0xea, 0xdc, 0x0c, 0x03, 0x1e, 0x7d}}
	iidICodecAPI              = guid{0x901db4c7, 0x31ce, 0x41a2, [8]byte{0x85, 0xdc, 0x8f, 0xa0, 0xbf, 0x41, 0xb8, 0xda}}
	iidIMF2DBuffer            = guid{0x7dc9d5f9, 0x9ed9, 0x44ec, [8]byte{0x9b, 0xbf, 0x06, 0x00, 0xbb, 0x58, 0x9f, 0xbb}}
	iidIMFDXGIBuffer          = guid{0xe7174cfa, 0x1c9e, 0x48b1, [8]byte{0x88, 0x66, 0x62, 0x62, 0x26, 0xbf, 0xc2, 0x58}}
	iidIDXGIFactory1          = guid{0x770aae78, 0xf26f, 0x4dba, [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87}}
	iidID3D11Texture2D        = guid{0x6f15aaf2, 0xd208, 0x4e89, [8]byte{0x9a, 0xb4, 0x48, 0x95, 0x35, 0xd3, 0x4f, 0x9c}}
	iidID3D11Multithread      = guid{0x9b7e4e00, 0x342c, 0x4106, [8]byte{0xa1, 0x9f, 0x4f, 0x27, 0x04, 0xf6, 0x89, 0xf0}}

	// Media types & formats
	mfMediaTypeVideo  = guid{0x73646976, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfVideoFormatNV12 = guid{0x3231564e, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}
	mfVideoFormatH264 = guid{0x34363248, 0x0000, 0x0010, [8]byte{0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}}

	// MF / MFT attributes
	mftFriendlyNameAttr          = guid{0x314ffbae, 0x523b, 0x4f58, [8]byte{0x88, 0x71, 0xf9, 0xd8, 0xde, 0xfa, 0xec, 0xfa}}
	mftEnumHardwareVendorIDAttr  = guid{0x3aecb0cc, 0x035b, 0x4bcc, [8]byte{0x81, 0x85, 0x2b, 0x8d, 0x55, 0x1e, 0xf3, 0xaf}}
	mfTransformAsync             = guid{0xf81a699a, 0x649a, 0x497d, [8]byte{0x8c, 0x73, 0x29, 0xf8, 0xfe, 0xd6, 0xad, 0x7a}}
	mfTransformAsyncUnlock       = guid{0xe5666d6b, 0x3422, 0x4eb6, [8]byte{0xa4, 0x21, 0xda, 0x7d, 0xb1, 0xf8, 0xe2, 0x07}}
	mfSAD3D11Aware               = guid{0x206b4fc8, 0xfcf9, 0x4c51, [8]byte{0xaf, 0xe3, 0x97, 0x64, 0x36, 0x9e, 0x33, 0xa0}}
	mfLowLatency                 = guid{0x9c27891a, 0xed7a, 0x40e1, [8]byte{0x88, 0xe8, 0xb2, 0x27, 0x27, 0xa0, 0x24, 0xee}}
	mfMTMajorType                = guid{0x48eba18e, 0xf8c9, 0x4687, [8]byte{0xbf, 0x11, 0x0a, 0x74, 0xc9, 0xf9, 0x6a, 0x8f}}
	mfMTSubtype                  = guid{0xf7e34c9a, 0x42e8, 0x4714, [8]byte{0xb7, 0x4b, 0xcb, 0x29, 0xd7, 0x2c, 0x35, 0xe5}}
	mfMTFrameSize                = guid{0x1652c33d, 0xd6b2, 0x4012, [8]byte{0xb8, 0x34, 0x72, 0x03, 0x08, 0x49, 0xa3, 0x7d}}
	mfMTFrameRate                = guid{0xc459a2e8, 0x3d2c, 0x4e44, [8]byte{0xb1, 0x32, 0xfe, 0xe5, 0x15, 0x6c, 0x7b, 0xb0}}
	mfMTPixelAspectRatio         = guid{0xc6376a1e, 0x8d0a, 0x4027, [8]byte{0xbe, 0x45, 0x6d, 0x9a, 0x0a, 0xd3, 0x9b, 0xb6}}
	mfMTAvgBitrate               = guid{0x20332624, 0xfb0d, 0x4d9e, [8]byte{0xbd, 0x0d, 0xcb, 0xf6, 0x78, 0x6c, 0x10, 0x2e}}
	mfMTInterlaceMode            = guid{0xe2724bb8, 0xe676, 0x4806, [8]byte{0xb4, 0xb2, 0xa8, 0xd6, 0xef, 0xb4, 0x4c, 0xcd}}
	mfMTYUVMatrix                = guid{0x3e23d450, 0x2c75, 0x4d25, [8]byte{0xa0, 0x0e, 0xb9, 0x16, 0x70, 0xd1, 0x23, 0x27}}
	mfMTVideoNominalRange        = guid{0xc21b8ee5, 0xb956, 0x4071, [8]byte{0x8d, 0xaf, 0x32, 0x5e, 0xdf, 0x5c, 0xab, 0x11}}
	mfMTMPEG2Profile             = guid{0xad76a80b, 0x2d5c, 0x4e0b, [8]byte{0xb3, 0x75, 0x64, 0xe5, 0x20, 0x13, 0x70, 0x36}}
	mfMTMPEGSequenceHeader       = guid{0x3c036de7, 0x3ad0, 0x4c9e, [8]byte{0x92, 0x16, 0xee, 0x6d, 0x6a, 0xc2, 0x1c, 0xb3}}
	mfMTMinimumDisplayAperture   = guid{0xd7388766, 0x18fe, 0x48c6, [8]byte{0xa1, 0x77, 0xee, 0x89, 0x48, 0x67, 0xc8, 0xc4}}
	mfMTGeometricAperture        = guid{0x66758743, 0x7e5f, 0x400d, [8]byte{0x98, 0x0a, 0xaa, 0x85, 0x96, 0xc8, 0x56, 0x96}}
	mfMTDefaultStride            = guid{0x644b4e48, 0x1e02, 0x4516, [8]byte{0xb0, 0xeb, 0xc0, 0x1c, 0xa9, 0xd4, 0x9a, 0xc6}}

	// ICodecAPI properties
	codecAPIAVLowLatencyMode           = guid{0x9d3ecd55, 0x89e8, 0x490a, [8]byte{0x97, 0x0a, 0x0c, 0x95, 0x48, 0xd5, 0xa5, 0x6e}}
	codecAPIAVEncMPVDefaultBPictures   = guid{0x8d390aac, 0xdc5c, 0x4200, [8]byte{0xb5, 0x7f, 0x81, 0x4d, 0x04, 0xba, 0xba, 0xb2}}
	codecAPIAVEncCommonRateControlMode = guid{0x1c0608e9, 0x370c, 0x4710, [8]byte{0x8a, 0x58, 0xcb, 0x61, 0x81, 0xc4, 0x24, 0x23}}
	codecAPIAVEncCommonMeanBitRate     = guid{0xf7222374, 0x2144, 0x4815, [8]byte{0xb5, 0x50, 0xa3, 0x7f, 0x8e, 0x12, 0xee, 0x52}}
	codecAPIAVEncCommonMaxBitRate      = guid{0x9651eae4, 0x39b9, 0x4ebf, [8]byte{0x85, 0xef, 0xd7, 0xf4, 0x44, 0xec, 0x74, 0x65}}
	codecAPIAVEncCommonBufferSize      = guid{0x0db96574, 0xb6a4, 0x4c8b, [8]byte{0x81, 0x06, 0x37, 0x73, 0xde, 0x03, 0x10, 0xcd}}
	codecAPIAVEncMPVGOPSize            = guid{0x95f31b26, 0x95a4, 0x41aa, [8]byte{0x93, 0x03, 0x24, 0x6a, 0x7f, 0xc6, 0xee, 0xf1}}
	codecAPIAVEncH264CABACEnable       = guid{0xee6cad62, 0xd305, 0x4248, [8]byte{0xa5, 0x0e, 0xe1, 0xb2, 0x55, 0xf7, 0xca, 0xf8}}
	codecAPIAVEncVideoForceKeyFrame    = guid{0x398c1b98, 0x8353, 0x475a, [8]byte{0x9e, 0xf2, 0x8f, 0x26, 0x5d, 0x26, 0x03, 0x45}}
	codecAPIAVDecVideoAccelH264        = guid{0xf7db8a2f, 0x4f48, 0x4ee8, [8]byte{0xae, 0x31, 0x8b, 0x6e, 0xbe, 0x55, 0x8a, 0xe2}}
)

// COM vtable indices
const (
	vtQueryInterface = 0
	vtAddRef         = 1
	vtRelease        = 2

	// IMFAttributes
	vtAttrGetUINT32          = 7
	vtAttrGetUINT64          = 8
	vtAttrGetGUID            = 10
	vtAttrGetStringLength    = 11
	vtAttrGetString          = 12
	vtAttrGetAllocatedString = 13
	vtAttrGetBlobSize        = 14
	vtAttrGetBlob            = 15
	vtAttrSetUINT32          = 21
	vtAttrSetUINT64          = 22
	vtAttrSetGUID            = 24

	// IMFActivate
	vtActivateObject = 33
	vtShutdownObject = 34

	// IMFMediaEventGenerator
	vtMEGGetEvent = 3

	// IMFMediaEvent
	vtEventGetType   = 33
	vtEventGetStatus = 35

	// IMFTransform
	vtMFTGetStreamCount       = 4
	vtMFTGetStreamIDs         = 5
	vtMFTGetInputStreamInfo   = 6
	vtMFTGetOutputStreamInfo  = 7
	vtMFTGetAttributes        = 8
	vtMFTGetInputAvailType    = 13
	vtMFTGetOutputAvailType   = 14
	vtMFTSetInputType         = 15
	vtMFTSetOutputType        = 16
	vtMFTGetInputCurrentType  = 17
	vtMFTGetOutputCurrentType = 18
	vtMFTProcessMessage       = 23
	vtMFTProcessInput         = 24
	vtMFTProcessOutput        = 25

	// IMFSample
	vtSampleSetTime         = 36
	vtSampleSetDuration     = 38
	vtSampleGetBufferCount  = 39
	vtSampleGetBufferByIdx  = 40
	vtSampleConvertContig   = 41
	vtSampleAddBuffer       = 42
	vtSampleGetTotalLength  = 45

	// IMFMediaBuffer
	vtBufLock             = 3
	vtBufUnlock           = 4
	vtBufGetCurrentLength = 5
	vtBufSetCurrentLength = 6

	// IMF2DBuffer
	vt2DBufLock2D   = 3
	vt2DBufUnlock2D = 4

	// IMFDXGIBuffer
	vtDXGIBufGetResource    = 3
	vtDXGIBufGetSubresource = 4

	// IMFDXGIDeviceManager
	vtDXGIMgrResetDevice = 7

	// ICodecAPI
	vtCodecAPIGetValue = 8
	vtCodecAPISetValue = 9

	// IDXGIFactory1 / IDXGIAdapter1 / IDXGIOutput
	vtDXGIFactoryEnumAdapters1 = 12
	vtDXGIAdapterEnumOutputs   = 7
	vtDXGIAdapterGetDesc1      = 10
	vtDXGIOutputGetDesc        = 7

	// ID3D11Device / Context / Texture2D / Multithread
	vtD3D11DeviceCreateTexture2D = 5
	vtD3D11CtxMap                = 14
	vtD3D11CtxUnmap              = 15
	vtD3D11CtxCopySubregion      = 46
	vtD3D11Tex2DGetDesc          = 10
	vtD3D11MTSetProtected        = 5
)

// Constants
const (
	coinitMultithreaded   = 0
	rpcEChangedMode       = 0x80010106
	clsctxInprocServer    = 1
	regdbEClassNotReg     = 0x80040154
	eNotImpl              = 0x80004001

	mfVersion        = 0x00020070 // (2 << 16) | 0x70
	mfStartupLite    = 1
	mfEventFlagNoWait = 1

	meTransformNeedInput     = 0x0259
	meTransformHaveOutput    = 0x025a
	meTransformDrainComplete = 0x025b

	mftMessageCommandFlush          = 0x00000000
	mftMessageCommandDrain          = 0x00000001
	mftMessageSetD3DManager         = 0x00000002
	mftMessageNotifyBeginStreaming  = 0x10000000
	mftMessageNotifyEndStreaming    = 0x10000001
	mftMessageNotifyStartOfStream   = 0x10000003
	mftMessageNotifyEndOfStream     = 0x10000004

	mftEnumFlagSyncMFT       = 0x01
	mftEnumFlagAsyncMFT      = 0x02
	mftEnumFlagHardware      = 0x04
	mftEnumFlagSortAndFilter = 0x40

	mftOutputStreamProvidesSamples    = 0x00000100
	mftOutputStreamCanProvideSamples  = 0x00000200

	mfENoMoreTypes           = 0xc00d36b9
	mfETransformStreamChange = 0xc00d6d61
	mfETransformNeedMore     = 0xc00d6d72
	mfENoEventsAvailable     = 0xc00d3e80
	mfENotAccepting          = 0xc00d36b5

	mftOutputDataBufFormatChange = 0x00000100

	mfVideoInterlaceProgressive = 2
	mfVideoTransferMatrixBT709  = 1
	mfNominalRange16_235        = 2

	eAVEncH264VProfileBase = 66
	eAVEncH264VProfileMain = 77

	eAVEncRateControlCBR               = 0
	eAVEncRateControlPeakConstrainedVBR = 1

	vtBool = 11
	vtUI4  = 19

	d3d11CreateDeviceBGRA         = 0x20
	d3d11CreateDeviceVideoSupport = 0x800
	d3d11SDKVersion               = 7
	d3d11DriverHardware           = 1
	d3d11DriverUnknown            = 0
	d3d11UsageStaging             = 3
	d3d11CPUAccessRead            = 0x20000
	d3d11MapRead                  = 1
	dxgiFormatNV12                = 103
)

var (
	dllOle32    = windows.NewLazySystemDLL("ole32.dll")
	dllMfplat   = windows.NewLazySystemDLL("mfplat.dll")
	dllD3d11    = windows.NewLazySystemDLL("d3d11.dll")
	dllDxgi     = windows.NewLazySystemDLL("dxgi.dll")
	dllKernel32 = windows.NewLazySystemDLL("kernel32.dll")
	dllPdh      = windows.NewLazySystemDLL("pdh.dll")

	procCoInitializeEx     = dllOle32.NewProc("CoInitializeEx")
	procCoUninitialize     = dllOle32.NewProc("CoUninitialize")
	procCoCreateInstance   = dllOle32.NewProc("CoCreateInstance")
	procCoTaskMemFree      = dllOle32.NewProc("CoTaskMemFree")

	procMFStartup                   = dllMfplat.NewProc("MFStartup")
	procMFShutdown                  = dllMfplat.NewProc("MFShutdown")
	procMFTEnumEx                   = dllMfplat.NewProc("MFTEnumEx")
	procMFCreateMediaType           = dllMfplat.NewProc("MFCreateMediaType")
	procMFCreateSample              = dllMfplat.NewProc("MFCreateSample")
	procMFCreateMemoryBuffer        = dllMfplat.NewProc("MFCreateMemoryBuffer")
	procMFCreateDXGIDeviceManager   = dllMfplat.NewProc("MFCreateDXGIDeviceManager")

	procD3D11CreateDevice  = dllD3d11.NewProc("D3D11CreateDevice")
	procCreateDXGIFactory1 = dllDxgi.NewProc("CreateDXGIFactory1")
	procGetProcessTimes    = dllKernel32.NewProc("GetProcessTimes")

	procPdhOpenQueryW                 = dllPdh.NewProc("PdhOpenQueryW")
	procPdhAddEnglishCounterW         = dllPdh.NewProc("PdhAddEnglishCounterW")
	procPdhCollectQueryData           = dllPdh.NewProc("PdhCollectQueryData")
	procPdhGetFormattedCounterArrayW  = dllPdh.NewProc("PdhGetFormattedCounterArrayW")
	procPdhCloseQuery                 = dllPdh.NewProc("PdhCloseQuery")
)

var mfRefMu sync.Mutex
var mfRefCount int

func mfAcquire() error {
	mfRefMu.Lock()
	defer mfRefMu.Unlock()
	if mfRefCount == 0 {
		if err := procMFStartup.Find(); err != nil {
			return fmt.Errorf("%w: %v", ErrMediaFoundationMissing, err)
		}
		hr, _, _ := procMFStartup.Call(mfVersion, mfStartupLite)
		if hrFailed(hr) {
			return fmt.Errorf("%w: MFStartup %#x", ErrMediaFoundationMissing, uint32(hr))
		}
	}
	mfRefCount++
	return nil
}

func mfRelease() {
	mfRefMu.Lock()
	defer mfRefMu.Unlock()
	if mfRefCount <= 0 {
		return
	}
	mfRefCount--
	if mfRefCount == 0 {
		procMFShutdown.Call()
	}
}

func comInitMTA() (needUninit bool, err error) {
	hr, _, _ := procCoInitializeEx.Call(0, coinitMultithreaded)
	if uint32(hr) == rpcEChangedMode {
		return false, nil
	}
	if hrFailed(hr) {
		return false, fmt.Errorf("screenshare: CoInitializeEx MTA failed: %#x", uint32(hr))
	}
	return true, nil
}

func comWord(p uintptr, i int) uintptr {
	return (*[1 << 16]uintptr)(*(*unsafe.Pointer)(unsafe.Pointer(&p)))[i]
}

// ptrFromUintptr converts a COM-owned native address to unsafe.Pointer without triggering go vet unsafeptr.
// The memory is unmanaged OS/COM memory whose lifetime is pinned by COM refcount / Lock/Unlock.
func ptrFromUintptr(p uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&p))
}

func comCall(obj uintptr, vtIdx int, args ...uintptr) uintptr {
	fn := comWord(comWord(obj, 0), vtIdx)
	var a [16]uintptr
	a[0] = obj
	n := copy(a[1:], args)
	r, _, _ := syscall.SyscallN(fn, a[:n+1]...)
	return r
}

func hrFailed(hr uintptr) bool { return int32(uint32(hr)) < 0 }

func comRelease(obj *uintptr) {
	if obj != nil && *obj != 0 {
		comCall(*obj, vtRelease)
		*obj = 0
	}
}

func comQI(obj uintptr, iid *guid) (uintptr, error) {
	var out uintptr
	hr := comCall(obj, vtQueryInterface, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if hrFailed(hr) || out == 0 {
		return 0, fmt.Errorf("QueryInterface %#x", uint32(hr))
	}
	return out, nil
}

func packUINT32Pair(hi, lo uint32) uint64 {
	return (uint64(hi) << 32) | uint64(lo)
}

func unpackUINT32Pair(v uint64) (hi, lo uint32) {
	return uint32(v >> 32), uint32(v & 0xffffffff)
}

func attrGetUINT32(obj uintptr, key *guid) (uint32, bool) {
	var v uint32
	hr := comCall(obj, vtAttrGetUINT32, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&v)))
	return v, !hrFailed(hr)
}

func attrGetUINT64(obj uintptr, key *guid) (uint64, bool) {
	var v uint64
	hr := comCall(obj, vtAttrGetUINT64, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&v)))
	return v, !hrFailed(hr)
}

func attrGetGUID(obj uintptr, key *guid) (guid, bool) {
	var g guid
	hr := comCall(obj, vtAttrGetGUID, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&g)))
	return g, !hrFailed(hr)
}

func attrGetString(obj uintptr, key *guid) (string, bool) {
	var length uint32
	if hr := comCall(obj, vtAttrGetStringLength, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&length))); hrFailed(hr) {
		// Fallback to GetAllocatedString (vt=13) in case an IMFActivate overrides it.
		var ptr uintptr
		if hr2 := comCall(obj, vtAttrGetAllocatedString, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&ptr)), uintptr(unsafe.Pointer(&length))); hrFailed(hr2) || ptr == 0 {
			return "", false
		}
		defer procCoTaskMemFree.Call(ptr)
		return windows.UTF16ToString(unsafe.Slice((*uint16)(ptrFromUintptr(ptr)), int(length)+1)), true
	}
	buf := make([]uint16, length+1)
	if hr := comCall(obj, vtAttrGetString, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&length))); hrFailed(hr) {
		return "", false
	}
	return windows.UTF16ToString(buf[:length]), true
}

func attrGetBlob(obj uintptr, key *guid) ([]byte, bool) {
	var sz uint32
	if hr := comCall(obj, vtAttrGetBlobSize, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&sz))); hrFailed(hr) || sz == 0 {
		return nil, false
	}
	buf := make([]byte, sz)
	if hr := comCall(obj, vtAttrGetBlob, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&buf[0])), uintptr(sz), uintptr(unsafe.Pointer(&sz))); hrFailed(hr) {
		return nil, false
	}
	return buf[:sz], true
}

func attrSetUINT32(obj uintptr, key *guid, v uint32) error {
	if hr := comCall(obj, vtAttrSetUINT32, uintptr(unsafe.Pointer(key)), uintptr(v)); hrFailed(hr) {
		return fmt.Errorf("SetUINT32 %#x", uint32(hr))
	}
	return nil
}

func attrSetUINT64(obj uintptr, key *guid, v uint64) error {
	if hr := comCall(obj, vtAttrSetUINT64, uintptr(unsafe.Pointer(key)), uintptr(v)); hrFailed(hr) {
		return fmt.Errorf("SetUINT64 %#x", uint32(hr))
	}
	return nil
}

func attrSetGUID(obj uintptr, key *guid, g *guid) error {
	if hr := comCall(obj, vtAttrSetGUID, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(g))); hrFailed(hr) {
		return fmt.Errorf("SetGUID %#x", uint32(hr))
	}
	return nil
}

// variant24 matches Windows x64 VARIANT layout (24 bytes).
type variant24 struct {
	vt        uint16
	reserved1 uint16
	reserved2 uint16
	reserved3 uint16
	val       uint64
	pad       uint64
}

func codecAPISetBool(codecAPI uintptr, key *guid, v bool) error {
	var vr variant24
	vr.vt = vtBool
	if v {
		vr.val = 0xffff // VARIANT_TRUE (-1)
	}
	hr := comCall(codecAPI, vtCodecAPISetValue, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&vr)))
	if hrFailed(hr) {
		return fmt.Errorf("ICodecAPI::SetValue(bool) %#x", uint32(hr))
	}
	return nil
}

func codecAPISetUI4(codecAPI uintptr, key *guid, v uint32) error {
	vr := variant24{vt: vtUI4, val: uint64(v)}
	hr := comCall(codecAPI, vtCodecAPISetValue, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&vr)))
	if hrFailed(hr) {
		return fmt.Errorf("ICodecAPI::SetValue(ui4) %#x", uint32(hr))
	}
	return nil
}

func codecAPIGetUI4(codecAPI uintptr, key *guid) (uint32, bool) {
	var vr variant24
	hr := comCall(codecAPI, vtCodecAPIGetValue, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&vr)))
	if hrFailed(hr) {
		return 0, false
	}
	return uint32(vr.val), true
}

func parseVendorAttr(s string) uint32 {
	u := strings.ToUpper(s)
	if idx := strings.Index(u, "VEN_"); idx >= 0 && len(u) >= idx+8 {
		if v, err := strconv.ParseUint(u[idx+4:idx+8], 16, 32); err == nil {
			return uint32(v)
		}
	}
	return 0
}

type dxgiAdapterDesc1 struct {
	Description           [128]uint16
	VendorID              uint32
	DeviceID              uint32
	SubSysID              uint32
	Revision              uint32
	DedicatedVideoMemory  uintptr
	DedicatedSystemMemory uintptr
	SharedSystemMemory    uintptr
	AdapterLuid           [2]uint32
	Flags                 uint32
}

type dxgiOutputDesc struct {
	DeviceName         [32]uint16
	Left, Top          int32
	Right, Bottom      int32
	AttachedToDesktop  int32
	Rotation           uint32
	Monitor            uintptr
}

type mftRegisterTypeInfo struct {
	MajorType guid
	Subtype   guid
}

type mftOutputStreamInfo struct {
	Flags     uint32
	Size      uint32
	Alignment uint32
}

type mftOutputDataBuffer struct {
	StreamID uint32
	_        uint32
	Sample   uintptr
	Status   uint32
	_        uint32
	Events   uintptr
}

type d3d11Texture2DDesc struct {
	Width, Height, MipLevels, ArraySize, Format uint32
	SampleCount, SampleQuality                  uint32
	Usage, BindFlags, CPUAccessFlags, MiscFlags uint32
}

type d3d11MappedSubresource struct {
	Data       uintptr
	RowPitch   uint32
	DepthPitch uint32
}

type d3d11Box struct {
	Left, Top, Front, Right, Bottom, Back uint32
}

// findDXGIAdapter returns an IDXGIAdapter1 matching targetVendorID (if != 0),
// or the adapter driving the primary display (left==0 && top==0), or 0 for default.
func findDXGIAdapter(targetVendorID uint32) (adapter uintptr, desc string, vendorID uint32) {
	if err := procCreateDXGIFactory1.Find(); err != nil {
		return 0, "", 0
	}
	var factory uintptr
	hr, _, _ := procCreateDXGIFactory1.Call(uintptr(unsafe.Pointer(&iidIDXGIFactory1)), uintptr(unsafe.Pointer(&factory)))
	if hrFailed(hr) || factory == 0 {
		return 0, "", 0
	}
	defer comRelease(&factory)

	var primaryAdapter uintptr
	var primaryDesc string
	var primaryVendor uint32

	for i := uintptr(0); ; i++ {
		var a uintptr
		if hrFailed(comCall(factory, vtDXGIFactoryEnumAdapters1, i, uintptr(unsafe.Pointer(&a)))) || a == 0 {
			break
		}
		var ad dxgiAdapterDesc1
		_ = comCall(a, vtDXGIAdapterGetDesc1, uintptr(unsafe.Pointer(&ad)))
		name := windows.UTF16ToString(ad.Description[:])

		if targetVendorID != 0 && ad.VendorID == targetVendorID {
			if primaryAdapter != 0 {
				comRelease(&primaryAdapter)
			}
			return a, name, ad.VendorID
		}

		isPrimary := false
		for j := uintptr(0); ; j++ {
			var out uintptr
			if hrFailed(comCall(a, vtDXGIAdapterEnumOutputs, j, uintptr(unsafe.Pointer(&out)))) || out == 0 {
				break
			}
			var od dxgiOutputDesc
			ok := !hrFailed(comCall(out, vtDXGIOutputGetDesc, uintptr(unsafe.Pointer(&od))))
			comRelease(&out)
			if ok && od.AttachedToDesktop != 0 && od.Left == 0 && od.Top == 0 {
				isPrimary = true
				break
			}
		}
		if isPrimary && primaryAdapter == 0 {
			primaryAdapter = a
			primaryDesc = name
			primaryVendor = ad.VendorID
			continue
		}
		comRelease(&a)
	}
	return primaryAdapter, primaryDesc, primaryVendor
}

type d3d11VideoCtx struct {
	device     uintptr
	ctx        uintptr
	mgr        uintptr
	resetToken uint32
	adapter    string
	vendorID   uint32
}

func newD3D11VideoCtx(targetVendorID uint32) (*d3d11VideoCtx, error) {
	adapter, desc, vid := findDXGIAdapter(targetVendorID)
	defer comRelease(&adapter)

	levels := []uint32{0xb100, 0xb000, 0xa100, 0xa000} // 11_1, 11_0, 10_1, 10_0
	var dev, ctx uintptr
	var level uint32
	driver := uintptr(d3d11DriverHardware)
	if adapter != 0 {
		driver = d3d11DriverUnknown
	}
	flags := uintptr(d3d11CreateDeviceBGRA | d3d11CreateDeviceVideoSupport)
	hr, _, _ := procD3D11CreateDevice.Call(
		adapter, driver, 0, flags,
		uintptr(unsafe.Pointer(&levels[0])), uintptr(len(levels)), d3d11SDKVersion,
		uintptr(unsafe.Pointer(&dev)), uintptr(unsafe.Pointer(&level)), uintptr(unsafe.Pointer(&ctx)),
	)
	if hrFailed(hr) {
		// Retry without 11_1 level (older drivers).
		hr, _, _ = procD3D11CreateDevice.Call(
			adapter, driver, 0, flags,
			uintptr(unsafe.Pointer(&levels[1])), uintptr(len(levels)-1), d3d11SDKVersion,
			uintptr(unsafe.Pointer(&dev)), uintptr(unsafe.Pointer(&level)), uintptr(unsafe.Pointer(&ctx)),
		)
	}
	if hrFailed(hr) || dev == 0 {
		return nil, fmt.Errorf("%w: D3D11CreateDevice %#x", ErrHardwareUnavailable, uint32(hr))
	}

	if mt, err := comQI(dev, &iidID3D11Multithread); err == nil {
		comCall(mt, vtD3D11MTSetProtected, 1)
		comRelease(&mt)
	}

	var resetToken uint32
	var mgr uintptr
	hr, _, _ = procMFCreateDXGIDeviceManager.Call(uintptr(unsafe.Pointer(&resetToken)), uintptr(unsafe.Pointer(&mgr)))
	if hrFailed(hr) || mgr == 0 {
		comRelease(&ctx)
		comRelease(&dev)
		return nil, fmt.Errorf("%w: MFCreateDXGIDeviceManager %#x", ErrHardwareUnavailable, uint32(hr))
	}
	if hr := comCall(mgr, vtDXGIMgrResetDevice, dev, uintptr(resetToken)); hrFailed(hr) {
		comRelease(&mgr)
		comRelease(&ctx)
		comRelease(&dev)
		return nil, fmt.Errorf("%w: IMFDXGIDeviceManager::ResetDevice %#x", ErrHardwareUnavailable, uint32(hr))
	}
	return &d3d11VideoCtx{
		device:     dev,
		ctx:        ctx,
		mgr:        mgr,
		resetToken: resetToken,
		adapter:    desc,
		vendorID:   vid,
	}, nil
}

func (d *d3d11VideoCtx) close() {
	if d == nil {
		return
	}
	comRelease(&d.mgr)
	comRelease(&d.ctx)
	comRelease(&d.device)
}

func createVideoMediaType(subtype *guid, w, h, fps int, bitrate int, isOutputH264 bool, profile uint32) (uintptr, error) {
	var mt uintptr
	hr, _, _ := procMFCreateMediaType.Call(uintptr(unsafe.Pointer(&mt)))
	if hrFailed(hr) || mt == 0 {
		return 0, fmt.Errorf("MFCreateMediaType %#x", uint32(hr))
	}
	if err := attrSetGUID(mt, &mfMTMajorType, &mfMediaTypeVideo); err != nil {
		comRelease(&mt)
		return 0, err
	}
	if err := attrSetGUID(mt, &mfMTSubtype, subtype); err != nil {
		comRelease(&mt)
		return 0, err
	}
	if w > 0 && h > 0 {
		_ = attrSetUINT64(mt, &mfMTFrameSize, packUINT32Pair(uint32(w), uint32(h)))
	}
	if fps > 0 {
		_ = attrSetUINT64(mt, &mfMTFrameRate, packUINT32Pair(uint32(fps), 1))
	}
	_ = attrSetUINT64(mt, &mfMTPixelAspectRatio, packUINT32Pair(1, 1))
	_ = attrSetUINT32(mt, &mfMTInterlaceMode, mfVideoInterlaceProgressive)
	if !isOutputH264 {
		_ = attrSetUINT32(mt, &mfMTYUVMatrix, mfVideoTransferMatrixBT709)
		_ = attrSetUINT32(mt, &mfMTVideoNominalRange, mfNominalRange16_235)
	} else {
		if bitrate > 0 {
			_ = attrSetUINT32(mt, &mfMTAvgBitrate, uint32(bitrate))
		}
		if profile > 0 {
			_ = attrSetUINT32(mt, &mfMTMPEG2Profile, profile)
		}
	}
	return mt, nil
}

// ProcessCPUTime returns total user+kernel CPU time consumed by the current process.
func ProcessCPUTime() time.Duration {
	var created, exited, kernel, user windows.Filetime
	h := windows.CurrentProcess()
	r, _, _ := procGetProcessTimes.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&created)),
		uintptr(unsafe.Pointer(&exited)),
		uintptr(unsafe.Pointer(&kernel)),
		uintptr(unsafe.Pointer(&user)),
	)
	if r == 0 {
		return 0
	}
	total100ns := uint64(kernel.HighDateTime)<<32 | uint64(kernel.LowDateTime) +
		uint64(user.HighDateTime)<<32 | uint64(user.LowDateTime)
	return time.Duration(total100ns * 100)
}

// GPUEngineSampler samples Windows PDH GPU Engine VideoEncode and VideoDecode utilization for a PID.
type GPUEngineSampler struct {
	query     uintptr
	counter   uintptr
	pidPrefix string
	ok        bool
}

type pdhFmtCounterValueDouble struct {
	CStatus uint32
	_       uint32
	Double  float64
}

type pdhFmtCounterValueItemDouble struct {
	Name  *uint16
	Value pdhFmtCounterValueDouble
}

const (
	pdhFmtDouble = 0x00000200
	pdhMoreData  = 0x800007d2
)

// NewGPUEngineSampler opens a PDH query tracking VideoEncode & VideoDecode utilization for pid.
func NewGPUEngineSampler(pid uint32) *GPUEngineSampler {
	s := &GPUEngineSampler{
		pidPrefix: fmt.Sprintf("pid_%d_", pid),
	}
	if err := procPdhOpenQueryW.Find(); err != nil {
		return s
	}
	if r, _, _ := procPdhOpenQueryW.Call(0, 0, uintptr(unsafe.Pointer(&s.query))); r != 0 {
		return s
	}
	path, _ := windows.UTF16PtrFromString(`\GPU Engine(*)\Utilization Percentage`)
	r, _, _ := procPdhAddEnglishCounterW.Call(s.query, uintptr(unsafe.Pointer(path)), 0, uintptr(unsafe.Pointer(&s.counter)))
	if r != 0 {
		s.Close()
		return s
	}
	// Prime initial sample (rate counters require two collections).
	procPdhCollectQueryData.Call(s.query)
	s.ok = true
	return s
}

func (s *GPUEngineSampler) readSums() (encPct, decPct float64, matched bool, ok bool) {
	if s.counter == 0 {
		return 0, 0, false, false
	}
	var bufSize, itemCount uint32
	r, _, _ := procPdhGetFormattedCounterArrayW.Call(s.counter, pdhFmtDouble, uintptr(unsafe.Pointer(&bufSize)), uintptr(unsafe.Pointer(&itemCount)), 0)
	if r != pdhMoreData && r != 0 {
		return 0, 0, false, false
	}
	if bufSize == 0 {
		return 0, 0, false, true
	}
	buf := make([]byte, bufSize)
	r, _, _ = procPdhGetFormattedCounterArrayW.Call(
		s.counter, pdhFmtDouble,
		uintptr(unsafe.Pointer(&bufSize)),
		uintptr(unsafe.Pointer(&itemCount)),
		uintptr(unsafe.Pointer(&buf[0])),
	)
	if r != 0 {
		return 0, 0, false, false
	}
	items := unsafe.Slice((*pdhFmtCounterValueItemDouble)(unsafe.Pointer(&buf[0])), int(itemCount))
	for _, it := range items {
		if it.Name == nil || it.Value.CStatus != 0 {
			continue
		}
		name := windows.UTF16PtrToString(it.Name)
		if !strings.Contains(name, s.pidPrefix) {
			continue
		}
		if strings.Contains(name, "engtype_VideoEncode") {
			encPct += it.Value.Double
			matched = true
		} else if strings.Contains(name, "engtype_VideoDecode") {
			decPct += it.Value.Double
			matched = true
		}
	}
	return encPct, decPct, matched, true
}

// Sample collects and returns summed per-engine (VideoEncode%, VideoDecode%) for the process.
func (s *GPUEngineSampler) Sample() (encodePct, decodePct float64, ok bool) {
	if s == nil || !s.ok || s.query == 0 {
		return 0, 0, false
	}
	if r, _, _ := procPdhCollectQueryData.Call(s.query); r != 0 {
		return 0, 0, false
	}
	e, d, _, ok := s.readSums()
	return e, d, ok
}

// Close closes the PDH query handle.
func (s *GPUEngineSampler) Close() {
	if s == nil || s.query == 0 {
		return
	}
	procPdhCloseQuery.Call(s.query)
	s.query = 0
	s.ok = false
}
