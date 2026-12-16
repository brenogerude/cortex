package docker

import (
	"bytes"
	"encoding/binary"
	"reflect"
	"strings"
	"testing"
)

func TestSplitFrames(t *testing.T) {
	frame := func(stream byte, s string) string {
		h := [8]byte{0: stream}
		binary.BigEndian.PutUint32(h[4:], uint32(len(s)))
		return string(h[:]) + s
	}
	long := strings.Repeat("x", maxLine*2)
	cases := []struct {
		given, then, in string
		want            []Line
	}{
		{"both streams", "each is told apart", frame(1, "t1 out\n") + frame(2, "t2 err\n"), []Line{{"t1", false, "out"}, {"t2", true, "err"}}},
		{"two lines in one frame", "they are split", frame(1, "t1 a\nt2 b\n"), []Line{{"t1", false, "a"}, {"t2", false, "b"}}},
		{"a line over two frames, the other stream between", "it is joined", frame(1, "t1 he") + frame(2, "t2 e\n") + frame(1, "llo\n"), []Line{{"t2", true, "e"}, {"t1", false, "hello"}}},
		{"an unfinished last line", "it is kept", frame(1, "t1 end"), []Line{{"t1", false, "end"}}},
		{"an empty line", "it is kept", frame(1, "t1 \n"), []Line{{"t1", false, ""}}},
		{"a line that is too long", "it is cut, the next is whole", frame(1, "t1 "+long+"\nt2 ok\n"), []Line{{"t1", false, long[:maxLine-3]}, {"t2", false, "ok"}}},
	}
	for _, c := range cases {
		t.Run("GIVEN "+c.given+": WHEN the output is read -> THEN "+c.then, func(t *testing.T) {
			var got []Line
			if err := splitFrames(bytes.NewReader([]byte(c.in)), func(l Line) { got = append(got, l) }); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("%.200v, want %.200v", got, c.want)
			}
		})
	}
}
