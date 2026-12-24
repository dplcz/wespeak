package pipeline

import (
	"math"
	"sync"

	"ts3client/voice/codec"
)

const (
	echoFrame    = codec.FrameSamplesPerChannel
	echoMaxDelay = codec.SampleRate * 300 / 1000
	echoTaps     = 192 // 4 ms of early reflections after the dominant acoustic path
	echoHistory  = echoMaxDelay + echoFrame + echoTaps
	echoMinPower = 1e-8 // -80 dBFS, mean square
)

// EchoCanceller estimates loudspeaker leakage using the rendered playback
// signal. It accepts 20 ms of 48 kHz mono or interleaved stereo float32 PCM.
// A mono render reference works best with voice, where both speakers play the
// same signal. It cannot model independent stereo content or long room tails.
//
// PushPlayback and ProcessCapture may run on different device goroutines.
// Only a bounded history copy is shared with the playback thread; delay search
// and filter adaptation never hold the playback lock. The zero value is ready.
type EchoCanceller struct {
	playMu  sync.Mutex
	render  [echoHistory]float32
	written int64

	captureMu sync.Mutex
	history   [echoHistory]float32
	mic       [echoFrame]float32
	filters   [2]echoFilter
	alignment echoAlignment
	channels  int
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
		e.filters = [2]echoFilter{}
		e.alignment = echoAlignment{}
	}
	if channels == 1 {
		copy(e.mic[:], pcm)
	} else {
		for i := range e.mic {
			e.mic[i] = (pcm[2*i] + pcm[2*i+1]) * 0.5
		}
	}
	start, reset, ok := e.alignment.locate(e.history[:], e.mic[:], written)
	if reset {
		e.filters = [2]echoFilter{}
	}
	if !ok {
		return
	}
	ref := e.history[start-echoTaps+1 : start+echoFrame]
	for ch := range channels {
		e.filters[ch].cancel(pcm[ch:], channels, ref)
	}
}

// Track a sample position on the render clock rather than a fixed distance
// from the last callback. Capture can run twice between two render callbacks.
type echoAlignment struct {
	next        int64
	lastWritten int64
	locked      bool
	candidate   bool
	misses      int
}

func (a *echoAlignment) locate(history, mic []float32, written int64) (start int, reset, ok bool) {
	base := written - echoHistory
	first := int(max(int64(echoTaps), -base))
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
		// A partial device write may splice two phases into one frame.
		// Even a wrong position can still correlate on repetitive audio.
		// Recheck immediately across brief bursts of disrupted frames,
		// then back off during sustained double talk.
		if score >= 0.96 {
			a.misses = 0
		} else {
			a.misses++
			if newPlayback && (a.misses <= 3 || a.misses%4 == 0) {
				pos, alt := findEcho(history, mic, first, last)
				if alt >= 0.94 && alt > score+0.02 {
					a.next = base + int64(pos+echoFrame)
					a.locked, a.candidate, a.misses = true, false, 0
					return pos, true, true
				}
				if score < 0.32 && a.misses >= 2 && alt >= 0.50 {
					a.next = base + int64(pos+echoFrame)
					a.locked, a.candidate, a.misses = false, true, 0
					return 0, true, false
				}
			}
		}
		if score >= 0.32 {
			a.next = base + int64(best+echoFrame)
			a.locked, a.candidate = true, false
			return best, false, true
		}
		if a.locked {
			// Keep the learned model during double talk. The output gate
			// still rejects an estimate unrelated to the microphone.
			return expected, false, true
		}
	}
	reset = a.locked || a.candidate
	a.locked, a.candidate = false, false
	if !newPlayback {
		return 0, reset, false
	}
	pos, score := findEcho(history, mic, first, last)
	if score < 0.36 {
		return 0, reset, false
	}
	a.next = base + int64(pos+echoFrame)
	a.misses = 0
	// An almost exact delayed copy is unambiguous. Otherwise require a
	// matching delay in the next frame to avoid fitting unrelated speech.
	a.locked = score > 0.99
	a.candidate = !a.locked
	return pos, true, a.locked
}

// Small corrections keep up with sample clock drift. Retain the current
// delay unless a neighbour is convincingly better.
func followEcho(history, mic []float32, expected, first, last int) (int, float64) {
	best, score := expected, echoMatch(history[expected:expected+echoFrame], mic)
	if score < 0.97 {
		for i := max(first, expected-3); i <= min(last, expected+3); i++ {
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

// A short box filter before decimation preserves narrow speech bands while
// allowing a bounded full delay search. Refine competing peaks at 48 kHz.
func findEcho(history, mic []float32, first, last int) (int, float64) {
	const step = 6
	const n = echoFrame / step
	var far [echoHistory / step]float32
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
	var sx, xx float64
	for _, v := range far[last/step : last/step+n] {
		sx += float64(v)
		xx += float64(v) * float64(v)
	}
	// Repetitive signals have equally strong peaks one period apart.
	// Choosing the newest peak exhausts the reference on the next capture
	// if the OS delivers a burst. Prefer earlier samples in a tie, keeping
	// a few frames free for playback that advances ahead of capture.
	preferred := first + (last-first)/5
	// Decimation can rank a nearby harmonic above the actual path.
	// Keep four distinct scores so repeats cannot crowd out other delays.
	type peak struct {
		pos   int
		score float64
	}
	var peaks [4]peak
	for i := last / step; i >= first/step; i-- {
		power := xx - sx*sx/n
		if power > echoMinPower*n {
			var cross float64
			for k, v := range far[i : i+n] {
				cross += float64(v) * float64(near[k])
			}
			cross -= sx * sy / n
			score := cross * cross / (power * yy)
			if score >= 0.08 && score >= peaks[len(peaks)-1].score-1e-9 {
				pos := i * step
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
		if i > first/step {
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
	return pos, score
}

// Each captured channel has its own gain and short normalized LMS filter.
type echoFilter struct {
	weights   [echoTaps]float32
	ready     bool
	converged bool
}

func (f *echoFilter) cancel(mic []float32, stride int, ref []float32) {
	var input, prediction [echoFrame]float32
	for i := range input {
		input[i] = mic[i*stride]
	}
	direct := ref[echoTaps-1:]
	if _, power := echoMoments(direct); power < echoMinPower*echoFrame {
		return
	}
	if !f.ready {
		if echoMatch(direct, input[:]) < 0.32 {
			return
		}
		var cross, power float64
		for i, v := range direct {
			cross += float64(v) * float64(input[i])
			power += float64(v) * float64(v)
		}
		gain := cross / power
		if math.Abs(gain) > 8 {
			return
		}
		f.weights[echoTaps-1] = float32(gain)
		f.ready = true
	}
	var xx, yy, xy float64
	for i, v := range input {
		var y float32
		for k, x := range ref[i : i+echoTaps] {
			y += x * f.weights[k]
		}
		prediction[i] = y
		xx += float64(v) * float64(v)
		yy += float64(y) * float64(y)
		xy += float64(v) * float64(y)
	}
	if xx < echoMinPower*echoFrame || yy < echoMinPower*echoFrame {
		return
	}
	coherence := xy * xy / (xx * yy)
	gain := xy / yy
	// If a brief splice or phase shift poisoned the learned taps while
	// the raw direct reference closely matches the mic, re-seed immediately
	// instead of staying stuck below the adaptation threshold.
	if coherence < 0.84 && echoMatch(direct, input[:]) > 0.96 {
		var cross, power float64
		for i, v := range direct {
			cross += float64(v) * float64(input[i])
			power += float64(v) * float64(v)
		}
		if directGain := cross / power; math.Abs(directGain) <= 8 {
			f.weights = [echoTaps]float32{}
			f.weights[echoTaps-1] = float32(directGain)
			f.converged = false
			xx, yy, xy = 0, 0, 0
			for i, v := range input {
				y := direct[i] * float32(directGain)
				prediction[i] = y
				xx += float64(v) * float64(v)
				yy += float64(y) * float64(y)
				xy += float64(v) * float64(y)
			}
			coherence = xy * xy / (xx * yy)
			gain = xy / yy
		}
	}
	// Never inject playback into an unrelated or silent microphone. During
	// double talk, freeze the filter and only subtract the previous estimate
	// when that would lower the energy of this frame.
	if coherence < 0.04 {
		return
	}
	// Follow abrupt speaker-level changes only on echo-dominated frames.
	if coherence > 0.96 && math.Abs(gain) < 8 {
		for i := range f.weights {
			f.weights[i] *= float32(gain)
		}
	} else {
		if gain < 0.6 {
			return
		}
		gain = 1
	}
	if coherence > 0.84 && (!f.converged || coherence > 0.97) {
		if coherence > 0.995 {
			f.converged = true
		}
		if coherence < 0.999999 {
			f.adapt(ref, input[:])
		}
	}
	for i, y := range prediction {
		mic[i*stride] = max(float32(-1), min(float32(1), input[i]-float32(gain)*y))
	}
}

// NLMS divides each update by the power in its render window so that a
// quiet speaker does not take longer to learn. The small floor bounds the
// correction at silence boundaries. Updates affect the next frame only.
func (f *echoFilter) adapt(ref, mic []float32) {
	var energy float64
	for _, v := range ref[:echoTaps-1] {
		energy += float64(v) * float64(v)
	}
	for i, v := range mic {
		row := ref[i : i+echoTaps]
		last := float64(row[echoTaps-1])
		energy += last * last
		var y float32
		for k, x := range row {
			y += x * f.weights[k]
		}
		step := 0.40 * (v - y) / float32(energy+1e-5)
		for k, x := range row {
			f.weights[k] += step * x
		}
		energy -= float64(row[0]) * float64(row[0])
	}
}
