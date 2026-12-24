package pipeline

import (
	"math"
	"sync"

	"ts3client/voice/codec"
)

const (
	echoFrame       = codec.FrameSamplesPerChannel       // 960 samples (20 ms @ 48 kHz)
	echoBlock       = 480                                // 10 ms sub-block (2 sub-blocks per frame)
	echoSubBlocks   = echoFrame / echoBlock              // 2
	echoSave        = echoFFTSize - echoBlock            // 544 overlap-save samples
	echoPartitions  = 8                                  // 8 * 10 ms = 80 ms tail length
	echoFarRingSize = echoPartitions + echoSubBlocks - 1 // 9 slots keep sb=0 and sb=1 distinct
	echoTail        = echoPartitions * echoBlock         // 3840 samples
	echoPreLead     = 240                                // 5 ms non-causal lead before dominant peak
	echoHistMargin  = echoTail + echoSave                // 4384 samples guarantee safe priming of all partitions
	echoMaxDelay    = codec.SampleRate * 400 / 1000
	echoHistory     = echoMaxDelay + echoFrame + echoPreLead + echoHistMargin + 2 // 24786 (multiple of 6)
	echoMinPower    = 1e-8                                                        // -80 dBFS mean square
	echoFindStep    = 6                                                           // 8 kHz coarse search
	echoFindBins    = echoHistory / echoFindStep
	echoFindNMS     = 120 // 2.5 ms minimum separation between coarse search peaks
)

// EchoCanceller estimates loudspeaker leakage using a delayed dual-filter
// (foreground/shadow) Partitioned Block Frequency-Domain Adaptive Filter
// (PBFDAF) over the rendered playback reference. It accepts 20 ms of 48 kHz
// mono or interleaved stereo float32 PCM.
//
// A mono render reference works best with voice, where both speakers play the
// same signal. PushPlayback and ProcessCapture may run on different device
// goroutines; only a bounded history copy is shared with the playback thread.
// The zero value is ready.
type EchoCanceller struct {
	playMu  sync.Mutex
	render  [echoHistory]float32
	written int64

	captureMu sync.Mutex
	history   [echoHistory]float32
	mic       [echoFrame]float32
	far       echoFarState
	filters   [2]echoFilter
	alignment echoAlignment
	channels  int

	// Reusable per-frame scratch (zero heap allocations on hot path).
	fftIn   [echoFFTSize]float32
	fftOut  [echoFFTSize]float32
	fftSpec [echoFFTBins]complex64
	fftWork [echoFFTHalf]complex64
	subIdx  [echoSubBlocks]int
	subPsd  [echoSubBlocks][echoFFTBins]float32
	subReg  [echoSubBlocks]float32
	subPwr  [echoSubBlocks]float64
	subMic  [echoBlock]float32
}

func NewEchoCanceller() *EchoCanceller { return &EchoCanceller{} }

// Reset drops all audio and learned coefficients, e.g. on device changes.
func (e *EchoCanceller) Reset() {
	e.captureMu.Lock()
	e.playMu.Lock()
	clear(e.render[:])
	e.written = 0
	e.playMu.Unlock()
	clear(e.history[:])
	clear(e.mic[:])
	e.far = echoFarState{}
	e.filters = [2]echoFilter{}
	e.alignment = echoAlignment{}
	e.channels = 0
	e.captureMu.Unlock()
}

func validEchoFrame(pcm []float32, channels int) bool {
	if (channels != 1 && channels != 2) || len(pcm) != echoFrame*channels {
		return false
	}
	for _, v := range pcm {
		if !(v >= -8 && v <= 8) {
			return false
		} // reject non-finite or corrupt device buffers
	}
	return true
}

// PushPlayback copies the actual output after mixing, volume and muting.
// Include silent frames so the delay estimate advances on the render clock.
func (e *EchoCanceller) PushPlayback(pcm []float32, channels int) {
	if !validEchoFrame(pcm, channels) {
		return
	}
	e.playMu.Lock()
	copy(e.render[:], e.render[echoFrame:])
	out := e.render[echoHistory-echoFrame:]
	if channels == 1 {
		copy(out, pcm)
	} else {
		for i := range out {
			out[i] = (pcm[2*i] + pcm[2*i+1]) * 0.5
		}
	}
	e.written += echoFrame
	e.playMu.Unlock()
}

// ProcessCapture subtracts the estimated echo in place before gain, VAD or
// noise suppression. Without a coherent reference it passes the input through.
func (e *EchoCanceller) ProcessCapture(pcm []float32, channels int) {
	if !validEchoFrame(pcm, channels) {
		return
	}
	e.captureMu.Lock()
	defer e.captureMu.Unlock()
	e.playMu.Lock()
	written := e.written
	if written != 0 {
		copy(e.history[:], e.render[:])
	}
	e.playMu.Unlock()
	if written == 0 {
		return
	}
	if e.channels != channels {
		e.channels = channels
		e.far = echoFarState{}
		e.filters = [2]echoFilter{}
		e.alignment = echoAlignment{}
	}
	downmixEchoMono(pcm, channels, e.mic[:])

	start, reset, ok := e.alignment.locate(e.history[:], e.mic[:], written)
	if reset {
		e.far = echoFarState{}
		e.filters = [2]echoFilter{}
	}
	if !ok {
		return
	}

	shift := min(echoPreLead, echoHistory-(start+echoFrame))
	absStart := written - echoHistory + int64(start)
	e.prepareFarFrame(start, shift, absStart)

	direct := e.history[start : start+echoFrame]
	for ch := range channels {
		e.filters[ch].processFrame(e, pcm[ch:], channels, direct, start, shift)
	}

	// Feed actual PBFDAF health back into alignment so multi-path rooms stay
	// locked and avoid hammering coarse delay search every few frames.
	healthy := false
	for ch := range channels {
		f := &e.filters[ch]
		if f.ready && f.pD > 0 && (f.pEfg < 0.20*f.pD || (f.lastCoh >= 0.30 && f.pEfg < 0.50*f.pD)) {
			healthy = true
			break
		}
	}
	e.alignment.setFilterHealth(healthy)
}

func downmixEchoMono(pcm []float32, channels int, dst []float32) {
	if channels == 1 {
		copy(dst, pcm)
		return
	}
	for i := range dst {
		dst[i] = (pcm[2*i] + pcm[2*i+1]) * 0.5
	}
}

// Track a sample position on the render clock rather than a fixed distance
// from the last callback. Capture can run twice between two render callbacks.
type echoAlignment struct {
	next          int64
	lastWritten   int64
	locked        bool
	candidate     bool
	filterHealthy bool
	misses        int
	accum         [echoFindBins]float32
	accumFrames   int
}

func (a *echoAlignment) setFilterHealth(healthy bool) {
	a.filterHealthy = healthy
	if healthy {
		a.misses = 0
	}
}

func (a *echoAlignment) clearAccum() {
	if a.accumFrames != 0 {
		clear(a.accum[:])
		a.accumFrames = 0
	}
}

func (a *echoAlignment) locate(history, mic []float32, written int64) (start int, reset, ok bool) {
	base := written - echoHistory
	first := int(max(int64(echoHistMargin), -base))
	last := echoHistory - echoFrame
	expected := int(a.next - base)
	newPlayback := written != a.lastWritten
	tracking := (a.locked || a.candidate) && expected >= first && expected <= last
	if !newPlayback && !tracking {
		// Never fit the same stale reference again after playback stopped.
		return 0, false, false
	}
	_, power := echoMoments(mic)
	// Startup silence can share a capture batch with the first audible frame.
	// It provides no information about which playback samples have arrived.
	if !tracking && power < echoMinPower*echoFrame {
		return 0, false, false
	}
	a.lastWritten = written
	if tracking {
		a.next += echoFrame
		if power < echoMinPower*echoFrame {
			return 0, false, false
		}
		best, score := followEcho(history, mic, expected, first, last)
		// Keep tracking quietly when either the direct reference matches closely
		// or the multi-tap PBFDAF filter is actively cancelling the room path.
		if score >= 0.96 || (a.filterHealthy && score >= 0.10) {
			a.misses = 0
		} else {
			a.misses++
			// Recheck quickly across brief splice bursts (even if previously
			// healthy) so an unambiguous delay jump (alt >= 0.94) recovers
			// immediately, then back off during sustained multi-path or double talk.
			recheck := a.misses <= 3 || a.misses%8 == 0
			if a.filterHealthy && a.misses > 3 {
				recheck = a.misses%16 == 0
			}
			if newPlayback && recheck {
				pos, alt := a.search(history, mic, first, last, false)
				if alt >= 0.94 && alt > score+0.02 {
					a.next = base + int64(pos+echoFrame)
					a.locked, a.candidate, a.filterHealthy, a.misses = true, false, false, 0
					a.clearAccum()
					return pos, true, true
				}
				if !a.filterHealthy && score < 0.32 && a.misses >= 2 && alt >= 0.50 && absEchoDistance(pos-expected) > echoPreLead/2 {
					a.next = base + int64(pos+echoFrame)
					a.locked, a.candidate, a.filterHealthy, a.misses = false, true, false, 0
					a.clearAccum()
					return 0, true, false
				}
			}
		}
		if a.locked || a.filterHealthy {
			// Only nudge the reference index on a very sharp direct-path peak
			// (e.g. true clock drift on a clean path). On multi-path rooms,
			// hold expected rock-steady so high-frequency phase does not jitter
			// and invalidate the learned 120 ms PBFDAF weights.
			if score >= 0.90 {
				a.next = base + int64(best+echoFrame)
				a.locked, a.candidate = true, false
				return best, false, true
			}
			a.locked, a.candidate = true, false
			return expected, false, true
		}
		if score >= 0.32 {
			a.next = base + int64(best+echoFrame)
			a.locked, a.candidate = true, false
			a.clearAccum()
			return best, false, true
		}
		if a.candidate {
			// Give a multi-path candidate enough active frames for PBFDAF to
			// learn the room IR before discarding it, since single-tap r^2 can
			// stay below 0.32 and early syllables may be brief.
			if a.misses <= 10 {
				return expected, false, true
			}
		}
	}
	reset = a.locked || a.candidate
	a.locked, a.candidate, a.filterHealthy = false, false, false
	if !newPlayback {
		return 0, reset, false
	}
	pos, score := a.search(history, mic, first, last, true)
	if score < 0.36 {
		return 0, reset, false
	}
	a.next = base + int64(pos+echoFrame)
	a.misses = 0
	// An almost exact delayed copy is unambiguous. Otherwise promote a
	// candidate that PBFDAF can verify and refine immediately.
	a.locked = score > 0.99
	a.candidate = !a.locked
	a.clearAccum()
	return pos, true, a.locked
}

// Small corrections keep up with sample clock drift. Retain the current
// delay unless a neighbour is convincingly better.
func followEcho(history, mic []float32, expected, first, last int) (int, float64) {
	best, score := expected, echoMatch(history[expected:expected+echoFrame], mic)
	if score < 0.97 {
		for i := max(first, expected-6); i <= min(last, expected+6); i++ {
			s := echoMatch(history[i:i+echoFrame], mic)
			if s > score+0.015 {
				best, score = i, s
			}
		}
	}
	return best, score
}

func echoMoments(x []float32) (sum, power float64) {
	for _, v := range x {
		sum += float64(v)
		power += float64(v) * float64(v)
	}
	return sum, max(0, power-sum*sum/float64(len(x)))
}

// Squared, mean-removed correlation is invariant to level and polarity.
func echoMatch(x, y []float32) float64 {
	sx, xx := echoMoments(x)
	sy, yy := echoMoments(y)
	if xx < echoMinPower*float64(len(x)) || yy < echoMinPower*float64(len(y)) {
		return 0
	}
	var xy float64
	for i, v := range x {
		xy += float64(v) * float64(y[i])
	}
	xy -= sx * sy / float64(len(x))
	return xy * xy / (xx * yy)
}

func absEchoDistance(x int) int { return max(x, -x) }

// search finds the best delay in [first, last] using 8 kHz coarse correlation
// with position NMS and optional multi-frame accumulation so heavily
// reverberant rooms (low single-frame 1-tap r^2) still lock reliably without
// false positives on unrelated speech.
func (a *echoAlignment) search(history, mic []float32, first, last int, accumulate bool) (int, float64) {
	const step = echoFindStep
	const n = echoFrame / step
	var far [echoFindBins]float32
	var near [n]float32
	for i := range far {
		var sum float32
		for _, v := range history[i*step : (i+1)*step] {
			sum += v
		}
		far[i] = sum / step
	}
	for i := range near {
		var sum float32
		for _, v := range mic[i*step : (i+1)*step] {
			sum += v
		}
		near[i] = sum / step
	}
	sy, yy := echoMoments(near[:])
	if yy < echoMinPower*n {
		return 0, 0
	}
	firstBin := first / step
	lastBin := last / step
	var sx, xx float64
	for _, v := range far[lastBin : lastBin+n] {
		sx += float64(v)
		xx += float64(v) * float64(v)
	}
	// Repetitive signals have equally strong peaks one period apart.
	// Choosing the newest peak exhausts the reference on the next capture
	// if the OS delivers a burst. Prefer earlier samples in a tie, keeping
	// a few frames free for playback that advances ahead of capture.
	preferred := first + (last-first)/5
	type peak struct {
		pos   int
		score float64
	}
	var peaks [8]peak
	var bestAccBin int
	var bestAccVal float32
	if accumulate {
		for i := range a.accum {
			a.accum[i] *= 0.85
		}
		a.accumFrames++
	}
	for i := lastBin; i >= firstBin; i-- {
		power := max(0, xx-sx*sx/n)
		if power > echoMinPower*n {
			var cross float64
			for k, v := range far[i : i+n] {
				cross += float64(v) * float64(near[k])
			}
			cross -= sx * sy / n
			score := cross * cross / (power * yy)
			if accumulate && score > 0.04 {
				acc := a.accum[i] + float32(score-0.04)
				a.accum[i] = acc
				if acc > bestAccVal {
					bestAccVal = acc
					bestAccBin = i
				}
			}
			if score >= 0.08 && score >= peaks[len(peaks)-1].score-1e-9 {
				pos := i * step
				merged := false
				for k, p := range peaks {
					if p.score == 0 {
						break
					}
					if math.Abs(score-p.score) <= 1e-9 && absEchoDistance(pos-p.pos) < echoFindNMS {
						if absEchoDistance(pos-preferred) < absEchoDistance(p.pos-preferred) {
							peaks[k].pos = pos
						}
						merged = true
						break
					}
					if absEchoDistance(pos-p.pos) < echoFindNMS {
						if score > p.score {
							peaks[k] = peak{pos, score}
						}
						merged = true
						break
					}
				}
				if !merged {
					for k, p := range peaks {
						if math.Abs(score-p.score) <= 1e-9 {
							if absEchoDistance(pos-preferred) < absEchoDistance(p.pos-preferred) {
								peaks[k].pos = pos
							}
							break
						}
						if score > p.score {
							copy(peaks[k+1:], peaks[k:])
							peaks[k] = peak{pos, score}
							break
						}
					}
				}
			}
		}
		if i > firstBin {
			add, drop := float64(far[i-1]), float64(far[i+n-1])
			sx += add - drop
			xx += add*add - drop*drop
		}
	}
	pos, score := 0, 0.0
	for _, p := range peaks {
		if p.score == 0 || score >= 0.9999 {
			break
		}
		for i := max(first, p.pos-step); i <= min(last, p.pos+step); i++ {
			if s := echoMatch(history[i:i+echoFrame], mic); s > score {
				pos, score = i, s
			}
		}
	}
	// If single-frame 1-tap correlation is weak (typical of multi-path rooms)
	// but the same delay bin keeps winning across multiple frames, promote it
	// as a candidate so PBFDAF can converge on the full room impulse response.
	if accumulate && score < 0.36 && a.accumFrames >= 4 && bestAccVal >= 0.35 {
		candPos := bestAccBin * step
		bestRefPos := candPos
		bestRefScore := 0.0
		for i := max(first, candPos-step); i <= min(last, candPos+step); i++ {
			if s := echoMatch(history[i:i+echoFrame], mic); s > bestRefScore {
				bestRefPos, bestRefScore = i, s
			}
		}
		if bestRefScore >= 0.08 {
			return bestRefPos, 0.40
		}
	}
	return pos, score
}

// Shared far-end partitioned FFT history for both capture channels.
type echoFarState struct {
	ring         [echoFarRingSize][echoFFTBins]complex64
	psd          [echoFFTBins]float32
	refPsdEnv    float32
	ringIdx      int
	primed       bool
	lastAbsStart int64
	lastShift    int
}

func echoRingSlot(ringIdx, m int) int {
	idx := ringIdx - m
	if idx < 0 {
		idx += echoFarRingSize
	}
	return idx
}

func (e *EchoCanceller) prepareFarFrame(start, shift int, absStart int64) {
	f := &e.far
	continuous := f.primed && shift == f.lastShift &&
		absStart >= f.lastAbsStart+echoFrame-6 &&
		absStart <= f.lastAbsStart+echoFrame+6

	if !continuous {
		f.ringIdx = 0
		clear(f.ring[:])
		clear(f.psd[:])
		sb0End := start + shift + echoBlock
		for m := echoPartitions - 1; m >= 1; m-- {
			pEnd := sb0End - m*echoBlock
			copy(e.fftIn[:], e.history[pEnd-echoFFTSize:pEnd])
			f.ringIdx = (f.ringIdx + 1) % echoFarRingSize
			echoRFFT(&e.fftIn, &f.ring[f.ringIdx], &e.fftWork)
		}
		for k := range echoFFTBins {
			var p float32
			for m := range echoPartitions - 1 {
				c := f.ring[echoRingSlot(f.ringIdx, m)][k]
				p += real(c)*real(c) + imag(c)*imag(c)
			}
			f.psd[k] = p
		}
		f.primed = true
	}
	f.lastAbsStart = absStart
	f.lastShift = shift

	for sb := range echoSubBlocks {
		bEnd := start + shift + (sb+1)*echoBlock
		copy(e.fftIn[:], e.history[bEnd-echoFFTSize:bEnd])
		var pwr float64
		for _, v := range e.fftIn[echoSave:] {
			pwr += float64(v) * float64(v)
		}
		e.subPwr[sb] = pwr
		f.ringIdx = (f.ringIdx + 1) % echoFarRingSize
		e.subIdx[sb] = f.ringIdx
		echoRFFT(&e.fftIn, &f.ring[f.ringIdx], &e.fftWork)
		var meanPsd float32
		for k := range echoFFTBins {
			var p float32
			for m := range echoPartitions {
				c := f.ring[echoRingSlot(f.ringIdx, m)][k]
				p += real(c)*real(c) + imag(c)*imag(c)
			}
			f.psd[k] = 0.70*f.psd[k] + 0.30*p
			mp := max(p, f.psd[k])
			e.subPsd[sb][k] = mp
			meanPsd += mp
		}
		meanPsd /= echoFFTBins
		if meanPsd > f.refPsdEnv {
			f.refPsdEnv += 0.30 * (meanPsd - f.refPsdEnv)
		} else {
			f.refPsdEnv += 0.005 * (meanPsd - f.refPsdEnv)
		}
		e.subReg[sb] = 0.02*max(meanPsd, 0.20*f.refPsdEnv) + 1e-4
	}
}

// Each captured channel owns a foreground/shadow PBFDAF filter pair plus an
// echo-aware residual echo suppressor (RES/NLP).
type echoFilter struct {
	fgW          [echoPartitions][echoFFTBins]complex64
	bgW          [echoPartitions][echoFFTBins]complex64
	ready        bool
	converged    bool
	pD           float64
	pEfg         float64
	pEbg         float64
	pYfg         float64
	lastCoh      float64
	echoCoupling float64
	farEnv       float64
	resGain      float32
	bgWins       int
	constrainM   int
	fgPred       [echoBlock]float32
	bgPred       [echoBlock]float32
	fgErr        [echoBlock]float32
	bgErr        [echoBlock]float32
	gradSpec     [echoFFTBins]complex64
}

func (f *echoFilter) seedDirect(e *EchoCanceller, gain float64, shift int) {
	clear(e.fftIn[:])
	e.fftIn[shift] = float32(gain)
	clear(f.fgW[:])
	echoRFFT(&e.fftIn, &f.fgW[0], &e.fftWork)
	f.bgW = f.fgW
	f.ready = true
	f.converged = false
	f.pD, f.pEfg, f.pEbg, f.pYfg = 0, 0, 0, 0
	f.bgWins = 0
}

func (f *echoFilter) predict(e *EchoCanceller, w *[echoPartitions][echoFFTBins]complex64, ringIdx int, dst *[echoBlock]float32) {
	clear(e.fftSpec[:])
	for m := range echoPartitions {
		xm := &e.far.ring[echoRingSlot(ringIdx, m)]
		wm := &w[m]
		for k := range echoFFTBins {
			e.fftSpec[k] += xm[k] * wm[k]
		}
	}
	echoIRFFT(&e.fftSpec, &e.fftOut, &e.fftWork)
	copy(dst[:], e.fftOut[echoSave:])
}

func (f *echoFilter) processFrame(e *EchoCanceller, mic []float32, stride int, direct []float32, start, shift int) {
	var frameIn [echoFrame]float32
	for i := range frameIn {
		frameIn[i] = mic[i*stride]
	}
	if _, power := echoMoments(direct); power < echoMinPower*echoFrame {
		f.resGain = 1.0
		return
	}

	// Fast cold-start direct-path seed: gives immediate cancellation on exact
	// delayed copies (and does not block PBFDAF when multi-path r^2 < 0.32).
	if !f.ready {
		match := echoMatch(direct, frameIn[:])
		if match >= 0.32 {
			var cross, pwr float64
			for i, v := range direct {
				cross += float64(v) * float64(frameIn[i])
				pwr += float64(v) * float64(v)
			}
			if g := cross / pwr; math.Abs(g) <= 8 {
				f.seedDirect(e, g, shift)
			}
		}
	}

	reseedChecked := false
	for sb := range echoSubBlocks {
		off := sb * echoBlock
		for i := range echoBlock {
			e.subMic[i] = frameIn[off+i]
		}
		f.processSubBlock(e, sb, direct, frameIn[:], start, shift, mic[off*stride:], stride, &reseedChecked)
	}
}

func (f *echoFilter) processSubBlock(e *EchoCanceller, sb int, direct, frameIn []float32, start, shift int, out []float32, stride int, reseedChecked *bool) {
	ringIdx := e.subIdx[sb]
	if f.ready {
		f.predict(e, &f.fgW, ringIdx, &f.fgPred)
	} else {
		clear(f.fgPred[:])
	}
	f.predict(e, &f.bgW, ringIdx, &f.bgPred)

	var powD, powYfg, powEfg, powYbg, powEbg, dotDYfg, dotDYbg float64
	for i := range echoBlock {
		d := e.subMic[i]
		yf := f.fgPred[i]
		yb := f.bgPred[i]
		ef := d - yf
		eb := d - yb
		f.fgErr[i] = ef
		f.bgErr[i] = eb
		fd, fyf, fyb := float64(d), float64(yf), float64(yb)
		powD += fd * fd
		powYfg += fyf * fyf
		powEfg += float64(ef) * float64(ef)
		powYbg += fyb * fyb
		powEbg += float64(eb) * float64(eb)
		dotDYfg += fd * fyf
		dotDYbg += fd * fyb
	}

	if powD < echoMinPower*echoBlock {
		return
	}

	var cohFG, gainFG, cohBG float64
	if powYfg >= echoMinPower*echoBlock {
		cohFG = dotDYfg * dotDYfg / (powD * powYfg)
		gainFG = dotDYfg / powYfg
	}
	if powYbg >= echoMinPower*echoBlock {
		cohBG = dotDYbg * dotDYbg / (powD * powYbg)
	}

	if f.ready && !*reseedChecked {
		directMatch := 0.0
		if cohFG < 0.84 || powEfg > 0.01*powD {
			directMatch = echoMatch(direct, frameIn)
		}
		if (cohFG < 0.84 && directMatch > 0.96) || (powEfg > 0.01*powD && directMatch > 0.99) {
			*reseedChecked = true
			var cross, pwr float64
			for i, v := range direct {
				cross += float64(v) * float64(frameIn[i])
				pwr += float64(v) * float64(v)
			}
			if g := cross / pwr; math.Abs(g) <= 8 {
				f.seedDirect(e, g, shift)
				f.predict(e, &f.fgW, ringIdx, &f.fgPred)
				f.bgPred = f.fgPred
				powYfg, powEfg, dotDYfg = 0, 0, 0
				for i := range echoBlock {
					d := e.subMic[i]
					yf := f.fgPred[i]
					ef := d - yf
					f.fgErr[i] = ef
					f.bgErr[i] = ef
					powYfg += float64(yf) * float64(yf)
					powEfg += float64(ef) * float64(ef)
					dotDYfg += float64(d) * float64(yf)
				}
				powYbg, powEbg, dotDYbg = powYfg, powEfg, dotDYfg
				if powYfg >= echoMinPower*echoBlock {
					cohFG = dotDYfg * dotDYfg / (powD * powYfg)
					gainFG = dotDYfg / powYfg
					cohBG = cohFG
				}
			}
		}
	}

	// Follow abrupt speaker-volume changes immediately on echo-dominated blocks.
	if f.ready && cohFG > 0.92 && gainFG > 0.02 && gainFG < 8 && math.Abs(gainFG-1.0) > 0.08 {
		fgScale := float32(gainFG)
		for m := range echoPartitions {
			for k := range echoFFTBins {
				f.fgW[m][k] *= complex(fgScale, 0)
				f.bgW[m][k] *= complex(fgScale, 0)
			}
		}
		powYfg, powEfg = 0, 0
		for i := range echoBlock {
			yf := f.fgPred[i] * fgScale
			ef := e.subMic[i] - yf
			f.fgPred[i] = yf
			f.bgPred[i] = yf
			f.fgErr[i] = ef
			f.bgErr[i] = ef
			powYfg += float64(yf) * float64(yf)
			powEfg += float64(ef) * float64(ef)
		}
		powYbg, powEbg, cohBG = powYfg, powEfg, cohFG
		gainFG = 1.0
	}

	// Shadow filter adaptation: runs freely whenever far-end has energy,
	// without any rigid coherence > 0.84 lockout.
	if e.subPwr[sb] >= echoMinPower*echoBlock {
		if f.ready && powEbg > 4.0*powD && powEbg > 4.0*powEfg {
			f.bgW = f.fgW
		} else {
			clear(e.fftIn[:echoSave])
			copy(e.fftIn[echoSave:], f.bgErr[:])
			echoRFFT(&e.fftIn, &f.gradSpec, &e.fftWork)

			reg := e.subReg[sb]

			mu := float32(0.70)
			leak := float32(0.999)
			if f.ready && cohBG < 0.25 && powEbg > 0.85*powD {
				// Softly slow shadow updates during likely double talk while
				// still allowing rapid recovery if the delay shifted.
				mu = 0.25
				leak = 1.0
			}
			for k := range echoFFTBins {
				scale := mu / (e.subPsd[sb][k] + reg)
				f.gradSpec[k] *= complex(scale, 0)
			}
			for m := range echoPartitions {
				xm := &e.far.ring[echoRingSlot(ringIdx, m)]
				bm := &f.bgW[m]
				for k := range echoFFTBins {
					g := f.gradSpec[k]
					x := xm[k]
					// g * conj(x)
					gr, gi := real(g), imag(g)
					xr, xi := real(x), imag(x)
					if leak != 1.0 {
						bm[k] *= complex(leak, 0)
					}
					bm[k] += complex(gr*xr+gi*xi, gi*xr-gr*xi)
				}
			}
			// Enforce exact linear FIR length on partition 0 plus one
			// round-robin tail partition per sub-block to prevent aliasing.
			f.constrainPartition(e, 0)
			if echoPartitions > 1 {
				m := 1 + (f.constrainM % (echoPartitions - 1))
				f.constrainPartition(e, m)
				f.constrainM++
			}
		}
	}

	// Update smoothed energies and copy shadow -> foreground when shadow wins.
	const alpha = 0.30
	if f.pD == 0 {
		f.pD, f.pEfg, f.pEbg, f.pYfg = powD, powEfg, powEbg, powYfg
	} else {
		f.pD += alpha * (powD - f.pD)
		f.pEfg += alpha * (powEfg - f.pEfg)
		f.pEbg += alpha * (powEbg - f.pEbg)
		f.pYfg += alpha * (powYfg - f.pYfg)
	}
	fastWin := powEbg < 0.65*powEfg && powEbg < 0.85*powD && cohBG >= 0.12
	steadyWin := f.pEbg < 0.92*f.pEfg && f.pEbg < 0.95*f.pD && cohBG >= 0.06
	if steadyWin {
		f.bgWins++
	} else {
		f.bgWins = 0
	}
	if fastWin || f.bgWins >= 2 {
		f.fgW = f.bgW
		f.ready = true
		f.fgPred = f.bgPred
		f.fgErr = f.bgErr
		powYfg, powEfg, cohFG = powYbg, powEbg, cohBG
		gainFG = 1.0
		if powYbg >= echoMinPower*echoBlock {
			gainFG = dotDYbg / powYbg
		}
		f.pEfg = f.pEbg
		f.pYfg = powYbg
		f.bgWins = 0
	}
	f.lastCoh = cohFG
	f.converged = f.ready && f.pD > 0 && f.pEfg < 0.25*f.pD

	// Update aligned far-end power envelope and learned acoustic echo coupling
	// (only on strongly converged, echo-dominated blocks so near-end speech never
	// inflates the expected-echo bound).
	var subRefPwr float64
	refOff := sb * echoBlock
	for i := range echoBlock {
		rv := float64(direct[refOff+i])
		subRefPwr += rv * rv
	}
	if subRefPwr > f.farEnv {
		f.farEnv = subRefPwr
	} else {
		f.farEnv *= 0.88
	}
	if f.ready && cohFG >= 0.70 && powEfg < 0.25*powD && subRefPwr >= echoMinPower*echoBlock*16 {
		c := powYfg / subRefPwr
		if c > 1e-8 && c < 64 {
			if f.echoCoupling == 0 {
				f.echoCoupling = c
			} else if c > f.echoCoupling {
				f.echoCoupling += 0.25 * (c - f.echoCoupling)
			} else {
				f.echoCoupling += 0.03 * (c - f.echoCoupling)
			}
		}
	}

	// Output gating: pass through untouched if no model, unrelated far-end,
	// or subtraction would raise frame energy.
	if !f.ready {
		f.resGain = 1.0
		return
	}
	if powYfg < echoMinPower*echoBlock {
		f.resGain = 1.0
		return
	}
	if cohFG < 0.04 {
		f.resGain = 1.0
		return
	}

	// If subtraction would raise energy (typical right after a small head turn
	// or mic shift), keep the mic input as the base residual so NLP can still
	// suppress verified echo bursts without adding anti-phase echo energy.
	outBase := &f.fgErr
	outPwr := powEfg
	if powEfg >= powD {
		outBase = &e.subMic
		outPwr = powD
	}

	// Echo-aware Residual Echo Suppressor (RES/NLP):
	// Mode A suppresses steady-state residual echo left near the noise floor.
	// Mode B suppresses brief echo bursts after small head/mic shifts where
	// the residual still correlates with the delayed far-end reference.
	// Both modes stay strictly transparent during near-end double talk.
	targetGain := float32(1.0)
	if f.echoCoupling > 0 && f.farEnv >= echoMinPower*echoBlock {
		expEcho := f.echoCoupling * f.farEnv
		if f.pEfg < 0.25*f.pD && outPwr < 0.25*powYfg && outPwr < 0.50*expEcho && powD <= 2.5*expEcho {
			targetGain = float32(max(0.12, min(1.0, 0.18+0.82*(outPwr/max(powYfg, 1e-18)))))
		} else if outPwr >= 0.25*powD && powD <= 4.0*expEcho {
			resMatch := echoResidualMatch(e.history[:], start+refOff, outBase[:])
			if resMatch >= 0.12 {
				strength := min(1.0, (resMatch-0.08)/0.12)
				targetGain = float32(max(0.06, 1.0-0.94*strength))
			}
		}
	}

	if f.resGain <= 0 || f.resGain > 1.0 {
		f.resGain = 1.0
	}
	if targetGain < f.resGain {
		f.resGain += 0.85 * (targetGain - f.resGain)
	} else if targetGain == 1.0 && outPwr >= 0.50*powYfg {
		// Release immediately on confirmed near-end onset so the first
		// syllable of double talk is never clipped.
		f.resGain = 1.0
	} else {
		f.resGain += 0.35 * (targetGain - f.resGain)
	}
	if f.resGain > 0.995 && targetGain == 1.0 {
		f.resGain = 1.0
	}

	if f.resGain == 1.0 && outBase == &e.subMic {
		return
	}
	g := f.resGain
	for i := range echoBlock {
		out[i*stride] = max(float32(-1), min(float32(1), outBase[i]*g))
	}
}

// echoResidualMatch measures the peak squared correlation between a residual
// sub-block and the aligned far-end reference within +-32 samples (+-0.67 ms),
// catching small head/mic shifts without reacting to uncorrelated near-end voice.
func echoResidualMatch(history []float32, refStart int, res []float32) float64 {
	var best float64
	last := len(history) - len(res)
	for d := -32; d <= 32; d += 4 {
		idx := refStart + d
		if idx < 0 || idx > last {
			continue
		}
		if s := echoMatch(history[idx:idx+len(res)], res); s > best {
			best = s
			if best >= 0.35 {
				break
			}
		}
	}
	return best
}

func (f *echoFilter) constrainPartition(e *EchoCanceller, m int) {
	echoIRFFT(&f.bgW[m], &e.fftOut, &e.fftWork)
	clear(e.fftOut[echoBlock:])
	echoRFFT(&e.fftOut, &f.bgW[m], &e.fftWork)
}
