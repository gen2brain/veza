package main

import (
	"math"
	"sync/atomic"
	"time"

	"github.com/gen2brain/iup-go/iup"

	"github.com/gen2brain/veza/internal/audio"
)

const (
	bellRate    = 48000
	bellTone    = 150 * time.Millisecond
	bellSilence = 200 * time.Millisecond
	bellPitch   = 880
)

var ringing atomic.Bool

func bellSamples() []float32 {
	tone := int(bellTone.Seconds() * bellRate)
	out := make([]float32, tone+int(bellSilence.Seconds()*bellRate))
	fade := bellRate / 100

	for i := range tone {
		level := 0.25
		if i < fade {
			level *= float64(i) / float64(fade)
		} else if left := tone - i; left < fade {
			level *= float64(left) / float64(fade)
		}

		out[i] = float32(level * math.Sin(2*math.Pi*bellPitch*float64(i)/bellRate))
	}

	return out
}

func beep() {
	if !ringing.CompareAndSwap(false, true) {
		return
	}

	go func() {
		defer ringing.Store(false)

		sink, _, err := audio.Open(bellRate, 1, 50*time.Millisecond)
		if err != nil {
			return
		}

		defer sink.Close()

		sink.Write(bellSamples())
	}()
}

func ring(s *session) {
	switch settings.Bell {
	case "sound":
		beep()
	case "mark":
		if !watching(s) && !s.rang.Swap(true) {
			retitle(s)
		}
	case "notify":
		if !watching(s) {
			notify(s.title, "The bell rang", nil, func(action int) {
				if action >= 0 {
					reveal(s)
				}
			})
		}
	}
}

func bellCallback(s *session) iup.TerminalBellFunc {
	return func(iup.Ihandle) int {
		ring(s)

		return iup.DEFAULT
	}
}
