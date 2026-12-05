package main

import (
	"encoding/binary"
	"time"

	"github.com/gen2brain/rdp"

	"github.com/gen2brain/veza/internal/audio"
)

const (
	soundQueue   = 64
	soundLatency = 150 * time.Millisecond
	soundRetry   = 5 * time.Second
)

type player struct {
	blocks chan rdp.Audio
	done   chan struct{}
	failed func(err error)
}

func newPlayer(failed func(err error)) *player {
	p := &player{blocks: make(chan rdp.Audio, soundQueue), done: make(chan struct{}), failed: failed}

	go p.run()

	return p
}

func (p *player) play(a rdp.Audio) {
	select {
	case p.blocks <- a:
	default:
	}
}

func (p *player) close() {
	close(p.blocks)
	<-p.done
}

func samples(a rdp.Audio, dst []float32) []float32 {
	dst = dst[:0]

	switch a.Bits {
	case 16:
		for i := 0; i+1 < len(a.Data); i += 2 {
			dst = append(dst, float32(int16(binary.LittleEndian.Uint16(a.Data[i:])))/32768)
		}
	case 8:
		for _, b := range a.Data {
			dst = append(dst, float32(int(b)-128)/128)
		}
	}

	return dst
}

func (p *player) run() {
	defer close(p.done)

	var (
		sink     audio.Sink
		rate, ch int
		buf      []float32
		broken   bool
		failed   time.Time
	)

	defer func() {
		if sink != nil {
			sink.Close()
		}
	}()

	for a := range p.blocks {
		if sink == nil || a.Rate != rate || a.Channels != ch {
			if sink != nil {
				sink.Close()
				sink = nil
			}

			if broken && a.Rate == rate && a.Channels == ch && time.Since(failed) < soundRetry {
				continue
			}

			opened, _, err := audio.Open(a.Rate, a.Channels, soundLatency)
			if err != nil {
				if !broken && p.failed != nil {
					p.failed(err)
				}

				broken, failed, rate, ch = true, time.Now(), a.Rate, a.Channels

				continue
			}

			sink, rate, ch, broken = opened, a.Rate, a.Channels, false
		}

		buf = samples(a, buf)

		if err := sink.Write(buf); err != nil {
			sink.Close()
			sink = nil
		}
	}
}
