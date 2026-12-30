//go:build !android && !ios

package screenshare

// NALUnit represents one H.264 NAL unit payload (excluding start code).
type NALUnit struct {
	Type byte
	Data []byte
}

// ParseAnnexBNALs splits an Annex-B byte stream (supporting 3-byte and 4-byte start codes).
func ParseAnnexBNALs(data []byte) []NALUnit {
	var out []NALUnit
	n := len(data)
	i := 0
	findStart := func(from int) (pos, codeLen int) {
		for j := from; j+3 <= n; j++ {
			if data[j] == 0 && data[j+1] == 0 {
				if data[j+2] == 1 {
					return j, 3
				}
				if j+4 <= n && data[j+2] == 0 && data[j+3] == 1 {
					return j, 4
				}
			}
		}
		return -1, 0
	}

	pos, codeLen := findStart(i)
	if pos < 0 {
		return nil
	}
	for pos >= 0 {
		nalStart := pos + codeLen
		nextPos, nextLen := findStart(nalStart)
		nalEnd := n
		if nextPos >= 0 {
			nalEnd = nextPos
		}
		// Trim trailing zero padding bytes before next start code.
		for nalEnd > nalStart && data[nalEnd-1] == 0 && nextPos >= 0 {
			nalEnd--
		}
		if nalEnd > nalStart {
			nalData := data[nalStart:nalEnd]
			out = append(out, NALUnit{
				Type: nalData[0] & 0x1f,
				Data: nalData,
			})
		}
		pos, codeLen = nextPos, nextLen
	}
	return out
}

// AppendAnnexB4 appends a 4-byte start code followed by nal payload.
func AppendAnnexB4(dst, nal []byte) []byte {
	dst = append(dst, 0x00, 0x00, 0x00, 0x01)
	return append(dst, nal...)
}

// ParamSetCache caches latest SPS/PPS NAL units and ensures every IDR carries inline [SPS][PPS][IDR].
type ParamSetCache struct {
	SPS []byte
	PPS []byte
}

// Seed parses Annex-B parameter sets (e.g. from MF_MT_MPEG_SEQUENCE_HEADER) and caches SPS/PPS.
func (c *ParamSetCache) Seed(annexB []byte) {
	for _, nal := range ParseAnnexBNALs(annexB) {
		switch nal.Type {
		case 7:
			c.SPS = append(c.SPS[:0], nal.Data...)
		case 8:
			c.PPS = append(c.PPS[:0], nal.Data...)
		}
	}
}

// Normalize normalizes an encoder access unit to 4-byte Annex-B start codes and injects
// cached [SPS][PPS] ahead of IDR frames whenever the encoder omitted them.
func (c *ParamSetCache) Normalize(raw []byte) (out []byte, isKey, hasParams, rawHadParams bool) {
	nals := ParseAnnexBNALs(raw)
	if len(nals) == 0 {
		return nil, false, false, false
	}
	var hasSPS, hasPPS bool
	for _, nal := range nals {
		switch nal.Type {
		case 5:
			isKey = true
		case 7:
			hasSPS = true
			c.SPS = append(c.SPS[:0], nal.Data...)
		case 8:
			hasPPS = true
			c.PPS = append(c.PPS[:0], nal.Data...)
		}
	}
	rawHadParams = hasSPS && hasPPS
	needPrepend := isKey && !rawHadParams && len(c.SPS) > 0 && len(c.PPS) > 0

	total := len(raw) + len(nals)*2 + 16
	if needPrepend {
		total += len(c.SPS) + len(c.PPS) + 8
	}
	out = make([]byte, 0, total)
	if needPrepend {
		out = AppendAnnexB4(out, c.SPS)
		out = AppendAnnexB4(out, c.PPS)
		hasParams = true
	} else {
		hasParams = rawHadParams
	}
	for _, nal := range nals {
		out = AppendAnnexB4(out, nal.Data)
	}
	return out, isKey, hasParams, rawHadParams
}
