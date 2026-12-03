package main

import (
	"bytes"
	"os"
	"testing"

	"github.com/gen2brain/h264/avc"
)

func TestAVCDecoder(t *testing.T) {
	const width, height = 64, 48

	stream, err := os.ReadFile("testdata/moving.264")
	if err != nil {
		t.Fatal(err)
	}

	want, err := os.ReadFile("testdata/moving.yuv")
	if err != nil {
		t.Fatal(err)
	}

	var units [][]byte

	start := 0

	for i := 0; i+4 <= len(stream); i++ {
		if !bytes.Equal(stream[i:i+4], []byte{0, 0, 0, 1}) && !(bytes.Equal(stream[i:i+3], []byte{0, 0, 1}) && (i == 0 || stream[i-1] != 0)) {
			continue
		}

		head := i + 4
		if stream[i+2] == 1 {
			head = i + 3
		}

		if kind := stream[head] & 0x1F; kind == 1 || kind == 5 {
			end := len(stream)

			for j := head; j+3 <= len(stream); j++ {
				if bytes.Equal(stream[j:j+3], []byte{0, 0, 1}) {
					end = j
					if stream[j-1] == 0 {
						end--
					}

					break
				}
			}

			units = append(units, stream[start:end])
			start = end
		}
	}

	frame := width * height * 3 / 2
	if len(units) != len(want)/frame {
		t.Fatalf("%d access units for %d frames", len(units), len(want)/frame)
	}

	dec, _ := newAVC()
	defer dec.Close()

	for i, unit := range units {
		pic, err := dec.Decode(unit)
		if err != nil || pic == nil {
			t.Fatalf("frame %d: %v, picture %v", i, err, pic != nil)
		}

		if pic.Rect.Dx() != width || pic.Rect.Dy() != height {
			t.Fatalf("frame %d is %v", i, pic.Rect)
		}

		ref := want[i*frame:]

		for y := range height {
			if !bytes.Equal(pic.Y[y*pic.YStride:y*pic.YStride+width], ref[y*width:(y+1)*width]) {
				t.Fatalf("frame %d: luma row %d differs from FFmpeg", i, y)
			}
		}

		for y := range height / 2 {
			cb := ref[width*height+y*width/2:]
			cr := ref[width*height*5/4+y*width/2:]

			if !bytes.Equal(pic.Cb[y*pic.CStride:y*pic.CStride+width/2], cb[:width/2]) || !bytes.Equal(pic.Cr[y*pic.CStride:y*pic.CStride+width/2], cr[:width/2]) {
				t.Fatalf("frame %d: chroma row %d differs from FFmpeg", i, y)
			}
		}
	}

	if len(avc.SplitAnnexB(units[0])) < 3 {
		t.Error("the first access unit should carry the parameter sets")
	}
}
