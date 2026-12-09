package sanitize

import "testing"

func TestString(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"plain", "hello world", "hello world"},
		{"newline and tab kept", "a\n\tb", "a\n\tb"},
		{"crlf", "a\r\nb", "a\nb"},
		{"color", "\x1b[31mred\x1b[0m", "red"},
		{"cursor move", "a\x1b[2;5Hb", "ab"},
		{"private csi", "\x1b[?2004lx", "x"},
		{"end bracketed paste", "x\x1b[201~y", "xy"},
		{"osc title bel", "\x1b]0;evil\x07ok", "ok"},
		{"osc st", "\x1b]52;c;aGk=\x1b\\ok", "ok"},
		{"dcs", "\x1bPq#0\x1b\\ok", "ok"},
		{"two char", "\x1bcok", "ok"},
		{"charset", "\x1b(Bok", "ok"},
		{"c0", "a\x03\x04\x08\x1a\x00b", "ab"},
		{"del", "a\x7fb", "ab"},
		{"c1 csi", "a\u009b31mb", "a31mb"},
		{"c1 osc", "a\u009db", "ab"},
		{"trailing esc", "ok\x1b", "ok"},
		{"unterminated osc", "ok\x1b]0;title", "ok"},
		{"invalid utf8", "a\xffb", "a�b"},
		{"unicode kept", "héllo · 日本", "héllo · 日本"},
	}
	for _, c := range cases {
		if got := String(c.in); got != c.want {
			t.Errorf("%s: String(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}
