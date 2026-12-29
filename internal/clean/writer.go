// SPDX-License-Identifier: GPL-3.0-or-later

package clean

import "io"

// Writer passes the live output of another program on to a terminal. Text, line breaks,
// tabs, carriage returns (progress lines) and colours pass; every other control character
// and escape sequence is dropped, also when it is split over several writes.
type Writer struct {
	W     io.Writer
	state int
	seq   []byte // a CSI sequence so far
	c2    bool   // the last byte was 0xC2, which starts a control character in UTF-8
}

const (
	text   = iota
	escape // after ESC
	csi    // in ESC [ …
	str    // in a string (OSC, DCS, …) up to BEL or ST
	strEsc // ESC within a string
	charset
)

// Write implements io.Writer. It reports all of p as written unless W fails.
func (w *Writer) Write(p []byte) (int, error) {
	out := make([]byte, 0, len(p)+1)
	for _, b := range p {
		out = w.next(out, b)
	}
	if len(out) > 0 {
		if _, err := w.W.Write(out); err != nil {
			return 0, err
		}
	}
	return len(p), nil
}

func (w *Writer) next(out []byte, b byte) []byte {
	if w.c2 {
		w.c2 = false
		switch {
		case b >= 0x80 && b < 0xa0:
			return out
		default:
			out = append(out, 0xc2)
		}
	}
	switch w.state {
	case escape:
		switch {
		case b == '[':
			w.state, w.seq = csi, append(w.seq[:0], 0x1b, '[')
		case b == ']' || b == 'P' || b == 'X' || b == '^' || b == '_':
			w.state = str
		case b >= 0x20 && b < 0x30: // one more character follows
			w.state = charset
		case b != 0x1b:
			w.state = text
		}
		return out
	case charset:
		w.state = text
		return out
	case csi:
		switch {
		case b == 0x1b:
			w.state = escape
		case b >= 0x40 && b <= 0x7e:
			w.state = text
			if b == 'm' && len(w.seq) < 40 {
				return append(append(out, w.seq...), b)
			}
		case b >= '0' && b <= ';':
			if len(w.seq) < 40 {
				w.seq = append(w.seq, b)
			}
		default: // not a colour: dropped up to its end
			for len(w.seq) < 40 {
				w.seq = append(w.seq, '0')
			}
		}
		return out
	case str:
		switch b {
		case 0x07:
			w.state = text
		case 0x1b:
			w.state = strEsc
		}
		return out
	case strEsc:
		w.state = str
		if b == '\\' {
			w.state = text
		}
		return out
	}
	switch {
	case b == 0x1b:
		w.state = escape
	case b == 0xc2:
		w.c2 = true
	case b == '\n' || b == '\r' || b == '\t' || (b >= 0x20 && b != 0x7f):
		return append(out, b)
	}
	return out
}
