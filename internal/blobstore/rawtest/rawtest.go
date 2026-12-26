// Package rawtest builds small, hand-made RAW photos (TIFF-based files
// with an embedded JPEG) for tests. No real photo is used. Import it only
// from tests.
package rawtest

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
)

// Photo describes a RAW file.
type Photo struct {
	Big         bool // big-endian (iPhone); little-endian otherwise (Galaxy)
	Width       int  // the image itself, as stored
	Height      int
	Orientation int
	Preview     []byte // embedded JPEG; nil: none
	PreviewW    int
	PreviewH    int
	Mask        []byte // a JPEG that is not the picture (a ProRAW's mask)
	// PreviewInFirst puts the preview into the first directory and the
	// image into a SubIFD, as an iPhone does; a Galaxy does the reverse.
	PreviewInFirst bool
	NotDNG         bool
	Make           string
	Pad            int // bytes before the directories (they may be anywhere)
}

// JPEG is a w x h picture, red on its left half and blue on the right.
func JPEG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{0, 0, 255, 255}
			if x < w/2 {
				c = color.RGBA{255, 0, 0, 255}
			}
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 90}); err != nil {
		panic(err)
	}
	return b.Bytes()
}

type entry struct {
	tag, typ uint16
	vals     []uint32
	text     string
}

// Bytes is the file.
func (p Photo) Bytes() []byte {
	var bo interface {
		binary.ByteOrder
		binary.AppendByteOrder
	} = binary.LittleEndian
	head := []byte("II*\x00")
	if p.Big {
		bo, head = binary.BigEndian, []byte("MM\x00*")
	}
	out := append(head, 0, 0, 0, 0)
	out = append(out, make([]byte, p.Pad)...)
	put := func(b []byte) uint32 {
		if len(out)%2 == 1 {
			out = append(out, 0)
		}
		at := uint32(len(out))
		out = append(out, b...)
		return at
	}
	dir := func(es []entry) uint32 {
		b := bo.AppendUint16(nil, uint16(len(es)))
		for _, e := range es {
			b = bo.AppendUint16(b, e.tag)
			b = bo.AppendUint16(b, e.typ)
			var v []byte
			n := len(e.vals)
			switch e.typ {
			case 1:
				for _, x := range e.vals {
					v = append(v, byte(x))
				}
			case 2:
				v = append([]byte(e.text), 0)
				n = len(v)
			case 3:
				for _, x := range e.vals {
					v = bo.AppendUint16(v, uint16(x))
				}
			case 4:
				for _, x := range e.vals {
					v = bo.AppendUint32(v, x)
				}
			}
			b = bo.AppendUint32(b, uint32(n))
			if len(v) > 4 {
				b = bo.AppendUint32(b, put(v))
			} else {
				b = append(b, append(v, 0, 0, 0, 0)[:4]...)
			}
		}
		return put(append(b, 0, 0, 0, 0))
	}
	picture := func(kind, w, h, compression, photometric uint32, data []byte) []entry {
		return []entry{{tag: 0xFE, typ: 4, vals: []uint32{kind}}, {tag: 0x100, typ: 4, vals: []uint32{w}}, {tag: 0x101, typ: 4, vals: []uint32{h}},
			{tag: 0x103, typ: 3, vals: []uint32{compression}}, {tag: 0x106, typ: 3, vals: []uint32{photometric}},
			{tag: 0x111, typ: 4, vals: []uint32{put(data)}}, {tag: 0x117, typ: 4, vals: []uint32{uint32(len(data))}}}
	}
	sensor := picture(0, uint32(p.Width), uint32(p.Height), 7, 34892, []byte("\xFF\xD8\xFF\xC3 sensor data"))
	first, subs := sensor, []uint32{}
	if p.Preview != nil {
		preview := picture(1, uint32(p.PreviewW), uint32(p.PreviewH), 7, 6, p.Preview)
		if p.PreviewInFirst {
			first, subs = preview, append(subs, dir(sensor))
		} else {
			subs = append(subs, dir(preview))
		}
	}
	if p.Mask != nil {
		subs = append(subs, dir(picture(65540, 1, 1, 34892, 52527, p.Mask)))
	}
	if p.Make != "" {
		first = append(first, entry{tag: 0x10F, typ: 2, text: p.Make})
	}
	if p.Orientation != 0 {
		first = append(first, entry{tag: 0x112, typ: 3, vals: []uint32{uint32(p.Orientation)}})
	}
	if len(subs) > 0 {
		first = append(first, entry{tag: 0x14A, typ: 4, vals: subs})
	}
	if !p.NotDNG {
		first = append(first, entry{tag: 0xC612, typ: 1, vals: []uint32{1, 4, 0, 0}})
	}
	bo.PutUint32(out[4:], dir(first))
	return out
}
