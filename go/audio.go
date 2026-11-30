package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"math"
	"strings"
)

const (
	liveChunkBytes      = 3200        // 100ms at 16kHz 16-bit mono
	defaultMaxRingBytes = 32000 * 300 // 5 minutes at 16kHz s16le mono (~9.6 MB fixed cap)
)

// pcmRingBuffer stores PCM audio in a pre-allocated fixed-size circular byte slice so long sessions
// maintain a completely flat, bounded memory footprint without dynamic slice growth.
type pcmRingBuffer struct {
	data     []byte
	writePos int
	size     int
}

func newPCMRingBuffer(capacity int) *pcmRingBuffer {
	if capacity < 2 {
		capacity = defaultMaxRingBytes
	}
	if capacity%2 != 0 {
		capacity--
	}
	return &pcmRingBuffer{data: make([]byte, capacity)}
}

func (b *pcmRingBuffer) Reset() {
	b.writePos = 0
	b.size = 0
}

func (b *pcmRingBuffer) Write(p []byte) {
	capLen := len(b.data)
	if capLen == 0 || len(p) == 0 {
		return
	}
	if len(p) >= capLen {
		tail := p[len(p)-capLen:]
		if len(p)%2 != 0 && capLen > 2 {
			tail = p[len(p)-(capLen-1):]
			copy(b.data, tail)
			b.writePos = capLen - 1
			b.size = capLen - 1
			return
		}
		copy(b.data, tail)
		b.writePos = 0
		b.size = capLen
		return
	}
	first := capLen - b.writePos
	if first >= len(p) {
		copy(b.data[b.writePos:], p)
	} else {
		copy(b.data[b.writePos:], p[:first])
		copy(b.data[0:], p[first:])
	}
	b.writePos = (b.writePos + len(p)) % capLen
	b.size += len(p)
	if b.size > capLen {
		b.size = capLen
	}
}

// Bytes returns a sample-aligned (even-length) linearized copy of the audio currently in the ring.
func (b *pcmRingBuffer) Bytes() []byte {
	if b.size < 2 || len(b.data) == 0 {
		return nil
	}
	capLen := len(b.data)
	var start, usable int
	if b.size < capLen {
		start = 0
		usable = b.size &^ 1
	} else if b.writePos%2 == 0 {
		start = b.writePos
		usable = capLen
	} else {
		start = (b.writePos + 1) % capLen
		usable = capLen - 2
	}
	if usable <= 0 {
		return nil
	}
	out := make([]byte, usable)
	if start+usable <= capLen {
		copy(out, b.data[start:start+usable])
	} else {
		first := capLen - start
		copy(out[:first], b.data[start:])
		copy(out[first:], b.data[:usable-first])
	}
	return out
}

// pcmRMS computes normalized RMS amplitude [0.0, 1.0] for 16-bit little-endian PCM.
func pcmRMS(pcm []byte) float64 {
	samples := len(pcm) / 2
	if samples == 0 {
		return 0
	}
	var sumSq float64
	for i := 0; i+1 < len(pcm); i += 2 {
		v := int16(binary.LittleEndian.Uint16(pcm[i : i+2]))
		f := float64(v)
		sumSq += f * f
	}
	return math.Sqrt(sumSq/float64(samples)) / 32768.0
}

// encodeWAV wraps raw 16kHz mono s16le PCM bytes in a standard 44-byte RIFF/WAV header.
func encodeWAV(pcm []byte) []byte {
	const (
		sampleRate = 16000
		channels   = 1
		bitsPer    = 16
	)
	byteRate := uint32(sampleRate * channels * bitsPer / 8)
	blockAlign := uint16(channels * bitsPer / 8)
	dataLen := uint32(len(pcm))

	var out bytes.Buffer
	out.Grow(44 + len(pcm))
	out.WriteString("RIFF")
	_ = binary.Write(&out, binary.LittleEndian, uint32(36+dataLen))
	out.WriteString("WAVEfmt ")
	_ = binary.Write(&out, binary.LittleEndian, uint32(16))
	_ = binary.Write(&out, binary.LittleEndian, uint16(1)) // PCM
	_ = binary.Write(&out, binary.LittleEndian, uint16(channels))
	_ = binary.Write(&out, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&out, binary.LittleEndian, byteRate)
	_ = binary.Write(&out, binary.LittleEndian, blockAlign)
	_ = binary.Write(&out, binary.LittleEndian, uint16(bitsPer))
	out.WriteString("data")
	_ = binary.Write(&out, binary.LittleEndian, dataLen)
	out.Write(pcm)
	return out.Bytes()
}

var _ = io.EOF

type duckedStream struct {
	index   int
	prevPct string
}

type pactlSinkInput struct {
	Index      int                                                      `json:"index"`
	Corked     bool                                                     `json:"corked"`
	Mute       bool                                                     `json:"mute"`
	Volume     map[string]struct{ ValuePercent string `json:"value_percent"` } `json:"volume"`
	Properties map[string]string                                        `json:"properties"`
}

func parseActivePlaybackStreams(raw []byte) []duckedStream {
	var inputs []pactlSinkInput
	if err := json.Unmarshal(raw, &inputs); err != nil {
		return nil
	}
	var out []duckedStream
	for _, in := range inputs {
		if in.Corked || in.Mute {
			continue
		}
		app := strings.ToLower(in.Properties["application.name"])
		bin := strings.ToLower(in.Properties["application.process.binary"])
		if strings.Contains(app, "voxstilus") || strings.Contains(bin, "pw-cat") {
			continue
		}
		pct := ""
		for _, ch := range in.Volume {
			if ch.ValuePercent != "" {
				pct = ch.ValuePercent
				break
			}
		}
		if pct == "" {
			continue
		}
		out = append(out, duckedStream{index: in.Index, prevPct: pct})
	}
	return out
}
