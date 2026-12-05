package audio

import (
	"time"
	"unsafe"

	"github.com/gen2brain/wasapi"
)

var backends = []backend{{"wasapi", openWASAPI}}

type wasapiSink struct {
	s *wasapi.Stream
}

func openWASAPI(rate, ch int, latency time.Duration) (Sink, error) {
	s, err := wasapi.OpenPlayback("", wasapi.Config{Rate: rate, Channels: ch, Format: wasapi.F32, Buffer: latency})
	if err != nil {
		return nil, err
	}

	return &wasapiSink{s: s}, nil
}

func (s *wasapiSink) Write(f []float32) error {
	if len(f) == 0 {
		return nil
	}

	_, err := s.s.Write(unsafe.Slice((*byte)(unsafe.Pointer(&f[0])), 4*len(f)))

	return err
}

func (s *wasapiSink) Close() error {
	return s.s.Close()
}
