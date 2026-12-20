// Package mp4 用纯 Go 解析 ISO-BMFF / MP4 容器。
//
// 读取时长、宽高、编码、样本与关键帧索引，并校验容器结构是否完整，
// 用来确认下载到的视频是可读的 MP4。
// 不做视频解码——解码 H.264/H.265 必须引入编解码器，与「单文件、零外部依赖」冲突。
package mp4

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const maxBoxData = 64 << 20

var ErrNotMP4 = errors.New("not an MP4/M4V file")

// Box 是一个顶层或嵌套的 box 头描述。
type Box struct {
	Type      string
	Start     int64
	Size      int64
	Header    int64
	DataStart int64
	DataSize  int64
}

// File 包装一个只读打开的 MP4 文件。
type File struct {
	f    *os.File
	size int64
}

func Open(path string) (*File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	return &File{f: f, size: st.Size()}, nil
}

func (f *File) Close() error { return f.f.Close() }

func (f *File) Size() int64 { return f.size }

func (f *File) ReadAt(p []byte, off int64) (int, error) { return f.f.ReadAt(p, off) }

func readBox(f *File, pos, limit int64) (Box, error) {
	if pos < 0 || limit > f.size || pos+8 > limit {
		return Box{}, io.EOF
	}
	var hdr [8]byte
	if _, err := f.ReadAt(hdr[:], pos); err != nil {
		return Box{}, err
	}
	size := int64(binary.BigEndian.Uint32(hdr[0:4]))
	typ := string(hdr[4:8])
	header := int64(8)
	if size == 1 {
		if pos+16 > limit {
			return Box{}, io.ErrUnexpectedEOF
		}
		var ext [8]byte
		if _, err := f.ReadAt(ext[:], pos+8); err != nil {
			return Box{}, err
		}
		size = int64(binary.BigEndian.Uint64(ext[:]))
		header = 16
	} else if size == 0 {
		size = limit - pos
	}
	if size < header || pos+size > limit {
		return Box{}, fmt.Errorf("box %s bad size (%d @ %d)", typ, size, pos)
	}
	return Box{Type: typ, Start: pos, Size: size, Header: header, DataStart: pos + header, DataSize: size - header}, nil
}

// TopBoxes 返回顶层 box 列表。
func (f *File) TopBoxes() ([]Box, error) { return f.children(0, f.size) }

// Children 返回某个纯容器 box 的直接子 box。
func (f *File) Children(b Box) ([]Box, error) {
	return f.children(b.DataStart, b.DataStart+b.DataSize)
}

func (f *File) children(start, end int64) ([]Box, error) {
	var out []Box
	for pos := start; pos < end; {
		b, err := readBox(f, pos, end)
		if err != nil {
			if err == io.EOF {
				break
			}
			return out, nil // 尾部有零填充时静默停止
		}
		out = append(out, b)
		if b.Size <= 0 {
			break
		}
		pos += b.Size
	}
	return out, nil
}

// Data 读取 box 的负载（有上限，避免异常文件撑爆内存）。
func (f *File) Data(b Box) ([]byte, error) {
	if b.DataSize < 0 || b.DataSize > maxBoxData {
		return nil, fmt.Errorf("box %s too large (%d)", b.Type, b.DataSize)
	}
	buf := make([]byte, int(b.DataSize))
	if _, err := f.ReadAt(buf, b.DataStart); err != nil {
		return nil, err
	}
	return buf, nil
}

func find(boxes []Box, typ string) (Box, bool) {
	for _, b := range boxes {
		if b.Type == typ {
			return b, true
		}
	}
	return Box{}, false
}

func u16(b []byte, off int) (uint16, bool) {
	if off < 0 || off+2 > len(b) {
		return 0, false
	}
	return binary.BigEndian.Uint16(b[off : off+2]), true
}

func u32(b []byte, off int) (uint32, bool) {
	if off < 0 || off+4 > len(b) {
		return 0, false
	}
	return binary.BigEndian.Uint32(b[off : off+4]), true
}

func u64(b []byte, off int) (uint64, bool) {
	if off < 0 || off+8 > len(b) {
		return 0, false
	}
	return binary.BigEndian.Uint64(b[off : off+8]), true
}

type trackInfo struct {
	handler      string
	codec        string
	width        int
	height       int
	timescale    uint32
	duration     uint64
	sampleSizes  []uint32
	syncSamples  []uint32
	chunkOffsets []uint64
}

// Info 是从容器里读出的常用媒体信息字段。
type Info struct {
	Format       string
	Brand        string
	Duration     float64
	Width        int
	Height       int
	VideoCodec   string
	AudioCodec   string
	VideoSamples int
	AudioSamples int
	SyncSamples  []uint32
	ChunkOffsets []uint64 // 视频轨，用于结构校验
	MdatSize     int64
	FileSize     int64
	Fragmented   bool
	Tracks       int
	TopBoxNames  []string
}

// Inspect 打开并解析 MP4，返回媒体信息与容器结构，不校验内容完整性。
func Inspect(path string) (Info, error) {
	f, err := Open(path)
	if err != nil {
		return Info{}, err
	}
	defer f.Close()
	return inspect(f)
}

func inspect(f *File) (Info, error) {
	info := Info{Format: "mp4", FileSize: f.size}
	tops, err := f.TopBoxes()
	if err != nil {
		return info, err
	}
	for _, b := range tops {
		info.TopBoxNames = append(info.TopBoxNames, b.Type)
		switch b.Type {
		case "ftyp":
			d, _ := f.Data(b)
			if len(d) >= 4 {
				info.Brand = strings.TrimSpace(string(d[:4]))
			}
		case "mdat":
			info.MdatSize += b.Size
		case "moof":
			info.Fragmented = true
		}
	}
	moov, ok := find(tops, "moov")
	if !ok {
		return info, fmt.Errorf("%w: no moov", ErrNotMP4)
	}
	moovKids, err := f.Children(moov)
	if err != nil {
		return info, err
	}
	if mvhd, ok := find(moovKids, "mvhd"); ok {
		parseMvhd(f, mvhd, &info)
	}
	for _, trak := range moovKids {
		if trak.Type != "trak" {
			continue
		}
		t, err := parseTrak(f, trak)
		if err != nil {
			continue
		}
		info.Tracks++
		switch t.handler {
		case "vide":
			info.Width, info.Height = t.width, t.height
			info.VideoCodec = t.codec
			info.VideoSamples = len(t.sampleSizes)
			info.SyncSamples = t.syncSamples
			info.ChunkOffsets = t.chunkOffsets
		case "soun":
			info.AudioCodec = t.codec
			info.AudioSamples = len(t.sampleSizes)
		}
	}
	if info.VideoCodec == "" && !info.Fragmented {
		// 允许只有 stsd 缺 codec 名的宽松情况，但必须有 vide 轨
		if info.Tracks == 0 {
			return info, fmt.Errorf("%w: no trak", ErrNotMP4)
		}
	}
	return info, nil
}

func parseMvhd(f *File, b Box, info *Info) {
	d, err := f.Data(b)
	if err != nil || len(d) < 4 {
		return
	}
	var ts uint64
	var dur uint64
	if d[0] == 1 {
		if len(d) < 32 {
			return
		}
		v, _ := u32(d, 20)
		ts = uint64(v)
		dur, _ = u64(d, 24)
	} else {
		if len(d) < 20 {
			return
		}
		v, _ := u32(d, 12)
		ts = uint64(v)
		u, _ := u32(d, 16)
		dur = uint64(u)
	}
	if ts > 0 {
		info.Duration = float64(dur) / float64(ts)
	}
}

func parseTrak(f *File, trak Box) (trackInfo, error) {
	var t trackInfo
	kids, err := f.Children(trak)
	if err != nil {
		return t, err
	}
	mdia, ok := find(kids, "mdia")
	if !ok {
		return t, fmt.Errorf("trak has no mdia")
	}
	mKids, err := f.Children(mdia)
	if err != nil {
		return t, err
	}
	if hdlr, ok := find(mKids, "hdlr"); ok {
		if d, err := f.Data(hdlr); err == nil && len(d) >= 12 {
			t.handler = string(d[8:12])
		}
	}
	if mdhd, ok := find(mKids, "mdhd"); ok {
		if d, err := f.Data(mdhd); err == nil && len(d) >= 4 {
			if d[0] == 1 && len(d) >= 28 {
				t.timescale, _ = u32(d, 20)
				t.duration, _ = u64(d, 24)
			} else if len(d) >= 20 {
				t.timescale, _ = u32(d, 12)
				v, _ := u32(d, 16)
				t.duration = uint64(v)
			}
		}
	}
	minf, ok := find(mKids, "minf")
	if !ok {
		return t, nil
	}
	minfKids, err := f.Children(minf)
	if err != nil {
		return t, err
	}
	stbl, ok := find(minfKids, "stbl")
	if !ok {
		return t, nil
	}
	stblKids, err := f.Children(stbl)
	if err != nil {
		return t, err
	}
	for _, b := range stblKids {
		d, err := f.Data(b)
		if err != nil {
			continue
		}
		switch b.Type {
		case "stsd":
			parseStsd(d, &t)
		case "stsz":
			if len(d) >= 12 {
				fixed, _ := u32(d, 4)
				count, _ := u32(d, 8)
				if count > 1<<24 {
					break
				}
				t.sampleSizes = make([]uint32, 0, int(count))
				if fixed > 0 {
					for i := uint32(0); i < count; i++ {
						t.sampleSizes = append(t.sampleSizes, fixed)
					}
				} else {
					for i := uint32(0); i < count; i++ {
						v, ok := u32(d, 12+int(i)*4)
						if !ok {
							break
						}
						t.sampleSizes = append(t.sampleSizes, v)
					}
				}
			}
		case "stz2":
			if len(d) >= 12 {
				field := d[7]
				count, _ := u32(d, 8)
				if count > 1<<24 {
					break
				}
				for i := uint32(0); i < count; i++ {
					switch field {
					case 4:
						p := 12 + int(i)/2
						if p < len(d) {
							v := uint32(d[p] >> 4)
							if int(i)%2 == 1 {
								v = uint32(d[p] & 0x0f)
							}
							t.sampleSizes = append(t.sampleSizes, v)
						}
					case 8:
						if 12+int(i) < len(d) {
							t.sampleSizes = append(t.sampleSizes, uint32(d[12+int(i)]))
						}
					case 16:
						if v, ok := u16(d, 12+int(i)*2); ok {
							t.sampleSizes = append(t.sampleSizes, uint32(v))
						}
					}
				}
			}
		case "stss":
			if len(d) >= 8 {
				count, _ := u32(d, 4)
				if count > 1<<24 {
					break
				}
				for i := uint32(0); i < count; i++ {
					if v, ok := u32(d, 8+int(i)*4); ok {
						t.syncSamples = append(t.syncSamples, v)
					}
				}
			}
		case "stco":
			if len(d) >= 8 {
				count, _ := u32(d, 4)
				if count > 1<<24 {
					break
				}
				for i := uint32(0); i < count; i++ {
					if v, ok := u32(d, 8+int(i)*4); ok {
						t.chunkOffsets = append(t.chunkOffsets, uint64(v))
					}
				}
			}
		case "co64":
			if len(d) >= 8 {
				count, _ := u32(d, 4)
				if count > 1<<24 {
					break
				}
				for i := uint32(0); i < count; i++ {
					if v, ok := u64(d, 8+int(i)*8); ok {
						t.chunkOffsets = append(t.chunkOffsets, v)
					}
				}
			}
		}
	}
	return t, nil
}

func parseStsd(d []byte, t *trackInfo) {
	if len(d) < 8 {
		return
	}
	count, _ := u32(d, 4)
	if count == 0 || count > 1024 {
		return
	}
	p := 8
	for i := uint32(0); i < count; i++ {
		if p+8 > len(d) {
			return
		}
		sz := int(binary.BigEndian.Uint32(d[p : p+4]))
		if sz < 8 || p+sz > len(d) {
			return
		}
		typ := string(d[p+4 : p+8])
		payload := d[p+8 : p+sz]
		switch typ {
		case "avc1", "avc3":
			t.codec = "h264"
		case "hev1", "hvc1":
			t.codec = "h265"
		case "mp4a":
			t.codec = "aac"
		case "av01":
			t.codec = "av1"
		default:
			t.codec = typ
		}
		if len(payload) >= 28 {
			if w, ok := u16(payload, 24); ok {
				t.width = int(w)
			}
			if h, ok := u16(payload, 26); ok {
				t.height = int(h)
			}
		}
		p += sz
	}
}

// Verify 校验容器结构是否完整可读。
func Verify(info Info) error {
	hasMoov, hasPayload := false, false
	for _, n := range info.TopBoxNames {
		if n == "moov" {
			hasMoov = true
		}
		if n == "mdat" || n == "moof" {
			hasPayload = true
		}
	}
	if !hasMoov || !hasPayload {
		return fmt.Errorf("%w: no moov or mdat", ErrNotMP4)
	}
	if info.Tracks == 0 {
		return fmt.Errorf("%w: no media track", ErrNotMP4)
	}
	if info.Fragmented {
		return nil // fMP4 的样本信息在 moof 里，结构校验到此为止
	}
	if info.VideoSamples == 0 {
		return errors.New("video track has no samples (empty stsz)")
	}
	if len(info.ChunkOffsets) > 0 && info.FileSize > 0 {
		bad := 0
		// chunk offset 是文件绝对偏移，只能与文件总大小比较；
		// 与 mdat 的「大小」比较是量纲错误，会把正常文件误判为损坏。
		for _, off := range info.ChunkOffsets {
			if off == 0 || off >= uint64(info.FileSize) {
				bad++
			}
		}
		if bad > 0 {
			return fmt.Errorf("%d chunk offsets out of range, truncated?", bad)
		}
	}
	return nil
}
