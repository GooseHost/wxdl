package mp4

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func mkbox(typ string, payload []byte) []byte {
	b := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint32(b[0:4], uint32(len(b)))
	copy(b[4:8], typ)
	copy(b[8:], payload)
	return b
}

func cat(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

func u32b(v uint32) []byte {
	b := make([]byte, 4)
	binary.BigEndian.PutUint32(b, v)
	return b
}

func mvhdBox() []byte {
	p := make([]byte, 100)
	p[0] = 0 // version 0
	copy(p[12:16], u32b(1000))
	copy(p[16:20], u32b(5000)) // 5 秒
	return mkbox("mvhd", p)
}

func hdlrBox(handler string) []byte {
	p := make([]byte, 12)
	copy(p[8:12], handler)
	return mkbox("hdlr", p)
}

func mdhdBox() []byte {
	p := make([]byte, 20)
	copy(p[12:16], u32b(1000))
	copy(p[16:20], u32b(5000))
	return mkbox("mdhd", p)
}

func stsdBox(video bool) []byte {
	var entry []byte
	if video {
		p := make([]byte, 78)
		binary.BigEndian.PutUint16(p[24:26], 1920)
		binary.BigEndian.PutUint16(p[26:28], 1080)
		entry = mkbox("avc1", p)
	} else {
		p := make([]byte, 28)
		// esds: version/flags + DecoderSpecificInfo(05 02 12 10)
		esds := mkbox("esds", []byte{0, 0, 0, 0, 0x05, 0x02, 0x12, 0x10})
		entry = mkbox("mp4a", append(p, esds...))
	}
	return mkbox("stsd", cat(make([]byte, 4), u32b(1), entry))
}

func stblBox(video bool, sizes []uint32, chunkOff uint32) []byte {
	stsz := make([]byte, 12+4*len(sizes))
	copy(stsz[8:12], u32b(uint32(len(sizes))))
	for i, s := range sizes {
		copy(stsz[12+i*4:], u32b(s))
	}
	stco := cat(make([]byte, 4), u32b(1), u32b(chunkOff))
	stsc := cat(make([]byte, 4), u32b(1), u32b(1), u32b(uint32(len(sizes))), u32b(1))
	var extra []byte
	if video {
		extra = cat(make([]byte, 4), u32b(1), u32b(1))
		extra = mkbox("stss", extra)
	}
	return mkbox("stbl", cat(stsdBox(video), mkbox("stsz", stsz), mkbox("stsc", stsc), mkbox("stco", stco), extra))
}

func trakBox(video bool, sizes []uint32, chunkOff uint32) []byte {
	mdia := mkbox("mdia", cat(mdhdBox(), hdlrBox(map[bool]string{true: "vide", false: "soun"}[video]),
		mkbox("minf", stblBox(video, sizes, chunkOff))))
	return mkbox("trak", mdia)
}

// buildSample 造一个含视频轨、可选音频轨的小 MP4，返回文件路径。
func buildSample(t *testing.T, withAudio bool) string {
	t.Helper()
	ftyp := mkbox("ftyp", []byte("isom0000isom"))
	vTrak := trakBox(true, []uint32{100, 200, 150}, 24)
	parts := [][]byte{mvhdBox(), vTrak}
	if withAudio {
		parts = append(parts, trakBox(false, []uint32{40, 60}, 600))
	}
	moov := mkbox("moov", cat(parts...))
	mdat := mkbox("mdat", make([]byte, 1024))
	path := filepath.Join(t.TempDir(), "sample.mp4")
	if err := os.WriteFile(path, cat(ftyp, moov, mdat), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestInspect(t *testing.T) {
	info, err := Inspect(buildSample(t, true))
	if err != nil {
		t.Fatal(err)
	}
	if info.Duration != 5 {
		t.Fatalf("duration = %v, want 5", info.Duration)
	}
	if info.Width != 1920 || info.Height != 1080 {
		t.Fatalf("size = %dx%d", info.Width, info.Height)
	}
	if info.VideoCodec != "h264" || info.AudioCodec != "aac" {
		t.Fatalf("codec = %s / %s", info.VideoCodec, info.AudioCodec)
	}
	if info.VideoSamples != 3 || info.AudioSamples != 2 || len(info.SyncSamples) != 1 {
		t.Fatalf("samples = %d / %d, sync = %v", info.VideoSamples, info.AudioSamples, info.SyncSamples)
	}
	if err := Verify(info); err != nil {
		t.Fatal(err)
	}
}

func TestRejectsGarbage(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.mp4")
	os.WriteFile(p, []byte("not a mp4 at all"), 0o644)
	if _, err := Inspect(p); err == nil {
		t.Fatal("应该拒绝非 MP4")
	}
}
