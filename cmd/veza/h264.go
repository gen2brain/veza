package main

import (
	"errors"
	"image"
	"sync/atomic"

	"github.com/gen2brain/h264/avc"
	"github.com/gen2brain/rdp"
)

var (
	errH264Format = errors.New("H.264 picture that is not 8-bit 4:2:0")
	h264Frames    atomic.Int64
)

type avcDecoder struct {
	d *avc.Decoder
}

func newAVC() (rdp.H264Decoder, error) {
	return &avcDecoder{d: &avc.Decoder{Threads: 1}}, nil
}

func (a *avcDecoder) Decode(data []byte) (*image.YCbCr, error) {
	var pics []*avc.Picture

	for _, nal := range avc.SplitAnnexB(data) {
		out, err := a.d.DecodeNAL(nal)
		pics = append(pics, out...)

		if err != nil {
			release(pics)

			return nil, err
		}
	}

	pics = append(pics, a.d.Flush()...)
	defer release(pics)

	if len(pics) == 0 {
		return nil, nil
	}

	h264Frames.Add(1)

	p := pics[len(pics)-1]
	if p.ChromaFormat != 1 || p.BitDepth != 8 || p.Y == nil {
		return nil, errH264Format
	}

	w, h := p.CropW, p.CropH
	out := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)

	for y := range h {
		copy(out.Y[y*out.YStride:y*out.YStride+w], p.Y[(p.CropY+y)*p.StrideY+p.CropX:])
	}

	cw, ch := (w+1)/2, (h+1)/2

	for y := range ch {
		from := (p.CropY/2+y)*p.StrideC + p.CropX/2
		copy(out.Cb[y*out.CStride:y*out.CStride+cw], p.Cb[from:])
		copy(out.Cr[y*out.CStride:y*out.CStride+cw], p.Cr[from:])
	}

	return out, nil
}

func release(pics []*avc.Picture) {
	for _, p := range pics {
		p.Release()
	}
}

func (a *avcDecoder) Close() error {
	a.d.Reset()

	return nil
}
