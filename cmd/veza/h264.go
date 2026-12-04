package main

import (
	"errors"
	"fmt"
	"image"
	"sync"
	"sync/atomic"

	"github.com/gen2brain/h264/avc"
	"github.com/gen2brain/hwdec"
	"github.com/gen2brain/rdp"
)

var (
	errH264Format = errors.New("H.264 picture that is not 8-bit 4:2:0")

	newSliceDecoder = hwdec.NewSliceDecoder

	hardwareH264 = sync.OnceValue(func() bool {
		d, err := newSliceDecoder(hwdec.Config{Codec: hwdec.H264, Width: 1280, Height: 720})
		if err != nil {
			return false
		}

		d.Close()

		return true
	})
)

const (
	maxAccelSizes = 8
	accelHolds    = 2
	maxReplay     = 64 << 20
)

type h264Counts struct {
	frames, hardware atomic.Int64
}

type avcDecoder struct {
	d      *avc.Decoder
	accel  *accelerator
	img    hwdec.Image
	counts *h264Counts

	since [][]byte
	size  int
	lost  bool
}

func newAVC() (rdp.H264Decoder, error) {
	return &avcDecoder{d: &avc.Decoder{Threads: 1}, counts: new(h264Counts)}, nil
}

func newH264(counts *h264Counts) func() (rdp.H264Decoder, error) {
	return func() (rdp.H264Decoder, error) {
		if !settings.HardwareVideo || !hardwareH264() {
			return &avcDecoder{d: &avc.Decoder{Threads: 1}, counts: counts}, nil
		}

		a := &accelerator{open: newSliceDecoder, all: map[hwdec.Config]hwdec.SliceDecoder{}}

		return &avcDecoder{d: &avc.Decoder{Threads: 1, Accel: a}, accel: a, counts: counts}, nil
	}
}

func (a *avcDecoder) Decode(data []byte) (*image.YCbCr, error) {
	if a.accel == nil {
		return a.counted(a.decode(data))
	}

	a.record(data)

	out, err := a.decode(data)
	if a.accel.err == nil {
		if out != nil {
			a.counts.hardware.Add(1)
		}

		return a.counted(out, err)
	}

	return a.counted(a.software())
}

func (a *avcDecoder) counted(out *image.YCbCr, err error) (*image.YCbCr, error) {
	if out != nil {
		a.counts.frames.Add(1)
	}

	return out, err
}

func (a *avcDecoder) record(data []byte) {
	for _, nal := range avc.SplitAnnexB(data) {
		if nal.Type == avc.NALSliceIDR {
			a.since, a.size, a.lost = a.since[:0], 0, false

			break
		}
	}

	if a.lost {
		return
	}

	if a.size += len(data); a.size > maxReplay {
		a.since, a.size, a.lost = nil, 0, true

		return
	}

	a.since = append(a.since, append([]byte(nil), data...))
}

func (a *avcDecoder) software() (*image.YCbCr, error) {
	a.d.Reset()
	a.accel.close()

	units := a.since
	a.d, a.accel, a.since, a.size = &avc.Decoder{Threads: 1}, nil, nil, 0

	var (
		out *image.YCbCr
		err error
	)

	for _, unit := range units {
		if pic, e := a.decode(unit); pic != nil || e != nil {
			out, err = pic, e
		}
	}

	return out, err
}

func (a *avcDecoder) decode(data []byte) (*image.YCbCr, error) {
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

	return a.picture(pics[len(pics)-1])
}

func (a *avcDecoder) picture(p *avc.Picture) (*image.YCbCr, error) {
	if p.ChromaFormat != 1 || p.BitDepth != 8 {
		return nil, errH264Format
	}

	y, cb, cr, strideY, strideC := p.Y, p.Cb, p.Cr, p.StrideY, p.StrideC

	if p.Surface != nil {
		s, ok := p.Surface.(hwdec.Surface)
		if !ok {
			return nil, hwdec.ErrCorrupt
		}

		if err := s.Map(&a.img); err != nil {
			return nil, err
		}

		m := &a.img
		if m.Layout != 420 || m.Depth != 8 || m.Width < p.CropX+p.CropW || m.Height < p.CropY+p.CropH {
			return nil, hwdec.ErrCorrupt
		}

		y, cb, cr, strideY, strideC = m.Y, m.Cb, m.Cr, m.StrideY, m.StrideC
	}

	if y == nil {
		return nil, errH264Format
	}

	w, h := p.CropW, p.CropH
	out := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)

	for row := range h {
		copy(out.Y[row*out.YStride:row*out.YStride+w], y[(p.CropY+row)*strideY+p.CropX:])
	}

	cw, ch := (w+1)/2, (h+1)/2

	for row := range ch {
		from := (p.CropY/2+row)*strideC + p.CropX/2
		copy(out.Cb[row*out.CStride:row*out.CStride+cw], cb[from:])
		copy(out.Cr[row*out.CStride:row*out.CStride+cw], cr[from:])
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

	if a.accel != nil {
		a.accel.close()
	}

	return nil
}

type accelerator struct {
	open func(c hwdec.Config) (hwdec.SliceDecoder, error)
	d    hwdec.SliceDecoder
	all  map[hwdec.Config]hwdec.SliceDecoder
	err  error
}

func (a *accelerator) fail(err error) error {
	if err != nil && a.err == nil && !errors.Is(err, hwdec.ErrCorrupt) {
		a.err = err
	}

	return err
}

func (a *accelerator) NewSurface(s *avc.SPS) (any, error) {
	if s.ChromaFormatIDC != 1 || s.BitDepthY() != 8 || s.BitDepthC() != 8 {
		return nil, a.fail(hwdec.ErrUnsupported)
	}

	c := hwdec.Config{Codec: hwdec.H264, Width: int(s.PicWidthInMbs()) * 16, Height: int(s.FrameHeightInMbs()) * 16,
		Surfaces: s.MaxDecFrameBuffering() + 1 + accelHolds}

	d := a.all[c]
	if d == nil {
		if len(a.all) == maxAccelSizes {
			return nil, a.fail(fmt.Errorf("%w: too many picture sizes", hwdec.ErrUnsupported))
		}

		var err error
		if d, err = a.open(c); err != nil {
			return nil, a.fail(err)
		}

		a.all[c] = d
	}

	a.d = d

	surface, err := d.NewSurface()
	if err != nil {
		return nil, a.fail(err)
	}

	return surface, nil
}

func (a *accelerator) FreeSurface(surface any) {
	if s, ok := surface.(hwdec.Surface); ok {
		s.Release()
	}
}

func accelRefs(list []avc.AccelRef) []hwdec.H264Ref {
	out := make([]hwdec.H264Ref, len(list))

	for i, r := range list {
		s, _ := r.Surface.(hwdec.Surface)
		out[i] = hwdec.H264Ref{Surface: s, FrameIdx: r.FrameIdx, POC: r.POC, Used: r.Used, Long: r.Long, Field: r.Field}
	}

	return out
}

func (a *accelerator) Begin(p *avc.AccelPicture) error {
	s, q := p.SPS, p.PPS

	surface, ok := p.Surface.(hwdec.Surface)
	if !ok {
		return a.fail(hwdec.ErrUnsupported)
	}

	return a.fail(a.d.BeginH264(&hwdec.H264Picture{
		Surface: surface, Refs: accelRefs(p.Refs), SPSData: p.SPSData, PPSData: p.PPSData,
		WidthMbs: int(s.PicWidthInMbs()), HeightMbs: int(s.FrameHeightInMbs()),
		FrameNum: p.FrameNum, POC: p.POC,
		Field: p.Field, Bottom: p.Bottom, Second: p.Second, MBAFF: p.MBAFF, Reference: p.Reference,

		ChromaFormatIDC:       int(s.ChromaFormatIDC),
		BitDepth:              int(s.BitDepthY()),
		BitDepthC:             int(s.BitDepthC()),
		FullRange:             s.Color().FullRange,
		MaxNumRefFrames:       int(s.MaxNumRefFrames),
		GapsInFrameNumAllowed: s.GapsInFrameNumAllowed,
		FrameMbsOnly:          s.FrameMbsOnly,
		MbAdaptiveFrameField:  s.MbAdaptiveFrameField,
		Direct8x8Inference:    s.Direct8x8Inference,
		MinLumaBiPred8x8:      s.LevelIDC >= 31,
		Log2MaxFrameNum:       int(s.Log2MaxFrameNumMinus4) + 4,
		PicOrderCntType:       int(s.PicOrderCntType),
		Log2MaxPicOrderCntLsb: int(s.Log2MaxPicOrderCntLsbMinus4) + 4,
		DeltaPicOrderZero:     s.DeltaPicOrderAlwaysZero,

		CABAC:               q.EntropyCodingMode,
		WeightedPred:        q.WeightedPred,
		WeightedBipredIDC:   int(q.WeightedBipredIDC),
		Transform8x8:        q.Transform8x8Mode,
		ConstrainedIntra:    q.ConstrainedIntraPred,
		BottomFieldPicOrder: q.BottomFieldPicOrderInFramePresent,
		DeblockingControl:   q.DeblockingFilterControlPresent,
		Redundant:           q.RedundantPicCntPresent,
		PicInitQpMinus26:    int(q.PicInitQpMinus26),
		PicInitQsMinus26:    int(q.PicInitQsMinus26),
		ChromaQpOffset:      [2]int{int(q.ChromaQpIndexOffset), int(q.SecondChromaQpIndexOffset)},

		Scaling4x4: p.Scaling4x4, Scaling8x8: p.Scaling8x8,
	}))
}

func (a *accelerator) Slice(s *avc.AccelSlice) error {
	h := s.Header

	q := &hwdec.H264Slice{
		Data: s.Data, HeaderBits: s.HeaderBits,
		FirstMb: int(h.FirstMbInSlice), Type: int(h.SliceType), DirectSpatial: h.DirectSpatialMvPred,
		CabacInitIDC: int(h.CabacInitIDC), QpDelta: int(h.SliceQpDelta),
		DisableDeblocking: int(h.DisableDeblockingFilterIDC),
		AlphaC0OffsetDiv2: int(h.SliceAlphaC0OffsetDiv2), BetaOffsetDiv2: int(h.SliceBetaOffsetDiv2),
		LumaLog2Denom: int(h.LumaLog2WeightDenom), ChromaLog2Denom: int(h.ChromaLog2WeightDenom),
	}

	if h.SliceType != avc.SliceI {
		q.NumRefIdx[0] = int(h.NumRefIdxL0ActiveMinus1) + 1
	}

	if h.SliceType == avc.SliceB {
		q.NumRefIdx[1] = int(h.NumRefIdxL1ActiveMinus1) + 1
	}

	for i, n := range q.NumRefIdx {
		if n == 0 {
			continue
		}

		q.List[i] = accelRefs(s.List[i])

		for _, w := range s.Weights[i] {
			q.Weights[i] = append(q.Weights[i], hwdec.H264Weight(w))
		}
	}

	return a.fail(a.d.SliceH264(q))
}

func (a *accelerator) End() error { return a.fail(a.d.End()) }

func (a *accelerator) close() {
	for _, d := range a.all {
		d.Close()
	}

	clear(a.all)
}
