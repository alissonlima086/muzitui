package library

import (
	"encoding/binary"
	"fmt"
	"io"
)

func getWAVDuration(r io.ReadSeeker) (float64, error) {
	var header [12]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return 0, err
	}
	if string(header[:4]) != "RIFF" || string(header[8:]) != "WAVE" {
		return 0, fmt.Errorf("not a wav")
	}
	var byteRate uint32
	var dataSize uint32
	for {
		var chunk [8]byte
		if _, err := io.ReadFull(r, chunk[:]); err != nil {
			break
		}
		size := binary.LittleEndian.Uint32(chunk[4:])
		switch string(chunk[:4]) {
		case "fmt ":
			if size < 16 {
				return 0, fmt.Errorf("invalid wav fmt chunk")
			}
			buf := make([]byte, 16)
			if _, err := io.ReadFull(r, buf); err != nil {
				return 0, err
			}
			byteRate = binary.LittleEndian.Uint32(buf[8:12])
			_, _ = r.Seek(int64(size)-16+int64(size%2), io.SeekCurrent)
		case "data":
			dataSize = size
			_, _ = r.Seek(int64(size)+int64(size%2), io.SeekCurrent)
		default:
			_, _ = r.Seek(int64(size)+int64(size%2), io.SeekCurrent)
		}
		if byteRate > 0 && dataSize > 0 {
			return float64(dataSize) / float64(byteRate), nil
		}
	}
	return 0, fmt.Errorf("wav duration metadata not found")
}

func getOggDuration(r io.ReadSeeker) (float64, error) {
	var sampleRate uint32
	var preSkip uint16
	var lastGranule uint64
	for {
		var header [27]byte
		if _, err := io.ReadFull(r, header[:]); err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				break
			}
			return 0, err
		}
		if string(header[:4]) != "OggS" {
			return 0, fmt.Errorf("invalid ogg page")
		}
		segmentCount := int(header[26])
		segments := make([]byte, segmentCount)
		if _, err := io.ReadFull(r, segments); err != nil {
			return 0, err
		}
		payloadSize := 0
		for _, segment := range segments {
			payloadSize += int(segment)
		}
		payload := make([]byte, payloadSize)
		if _, err := io.ReadFull(r, payload); err != nil {
			return 0, err
		}
		granule := binary.LittleEndian.Uint64(header[6:14])
		if granule != ^uint64(0) {
			lastGranule = granule
		}
		if sampleRate == 0 {
			if len(payload) >= 12 && string(payload[:8]) == "OpusHead" {
				sampleRate = 48000
				preSkip = binary.LittleEndian.Uint16(payload[10:12])
			} else if len(payload) >= 16 && payload[0] == 1 && string(payload[1:7]) == "vorbis" {
				sampleRate = binary.LittleEndian.Uint32(payload[12:16])
			}
		}
	}
	if sampleRate == 0 || lastGranule <= uint64(preSkip) {
		return 0, fmt.Errorf("ogg duration metadata not found")
	}
	return float64(lastGranule-uint64(preSkip)) / float64(sampleRate), nil
}

func getM4ADuration(r io.ReadSeeker) (float64, error) {
	end, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return 0, err
	}
	moovStart, moovEnd, err := findMP4Box(r, 0, end, "moov")
	if err != nil {
		return 0, err
	}
	mvhdStart, _, err := findMP4Box(r, moovStart, moovEnd, "mvhd")
	if err != nil {
		return 0, err
	}
	if _, err := r.Seek(mvhdStart, io.SeekStart); err != nil {
		return 0, err
	}
	var version [4]byte
	if _, err := io.ReadFull(r, version[:]); err != nil {
		return 0, err
	}
	if version[0] == 1 {
		var data [28]byte
		if _, err := io.ReadFull(r, data[:]); err != nil {
			return 0, err
		}
		timescale := binary.BigEndian.Uint32(data[16:20])
		duration := binary.BigEndian.Uint64(data[20:28])
		if timescale == 0 {
			return 0, fmt.Errorf("invalid m4a timescale")
		}
		return float64(duration) / float64(timescale), nil
	}
	var data [16]byte
	if _, err := io.ReadFull(r, data[:]); err != nil {
		return 0, err
	}
	timescale := binary.BigEndian.Uint32(data[8:12])
	duration := binary.BigEndian.Uint32(data[12:16])
	if timescale == 0 {
		return 0, fmt.Errorf("invalid m4a timescale")
	}
	return float64(duration) / float64(timescale), nil
}

func findMP4Box(r io.ReadSeeker, start, end int64, target string) (int64, int64, error) {
	for offset := start; offset+8 <= end; {
		if _, err := r.Seek(offset, io.SeekStart); err != nil {
			return 0, 0, err
		}
		var header [8]byte
		if _, err := io.ReadFull(r, header[:]); err != nil {
			return 0, 0, err
		}
		size := int64(binary.BigEndian.Uint32(header[:4]))
		headerSize := int64(8)
		if size == 1 {
			var extended [8]byte
			if _, err := io.ReadFull(r, extended[:]); err != nil {
				return 0, 0, err
			}
			size = int64(binary.BigEndian.Uint64(extended[:]))
			headerSize = 16
		} else if size == 0 {
			size = end - offset
		}
		if size < headerSize || offset+size > end {
			return 0, 0, fmt.Errorf("invalid mp4 box")
		}
		if string(header[4:8]) == target {
			return offset + headerSize, offset + size, nil
		}
		offset += size
	}
	return 0, 0, fmt.Errorf("mp4 box %s not found", target)
}

func getFLACDuration(r io.ReadSeeker) (float64, error) {
	var magic [4]byte
	if _, err := io.ReadFull(r, magic[:]); err != nil {
		return 0, err
	}
	if string(magic[:]) != "fLaC" {
		return 0, fmt.Errorf("not a flac")
	}

	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return 0, err
	}
	if (header[0] & 0x7F) != 0 {
		return 0, fmt.Errorf("not streaminfo")
	}

	var streamInfo [34]byte
	if _, err := io.ReadFull(r, streamInfo[:]); err != nil {
		return 0, err
	}

	sr := uint32(streamInfo[10])<<12 | uint32(streamInfo[11])<<4 | uint32(streamInfo[12])>>4
	totalSamples := uint64(streamInfo[13]&0x0F)<<32 |
		uint64(streamInfo[14])<<24 |
		uint64(streamInfo[15])<<16 |
		uint64(streamInfo[16])<<8 |
		uint64(streamInfo[17])

	if sr == 0 {
		return 0, fmt.Errorf("invalid sample rate")
	}
	return float64(totalSamples) / float64(sr), nil
}

var (
	mp3Bitrates = map[string][]int{
		"v1l3": {0, 32000, 40000, 48000, 56000, 64000, 80000, 96000, 112000, 128000, 160000, 192000, 224000, 256000, 320000, 0},
		"v2l3": {0, 8000, 16000, 24000, 32000, 40000, 48000, 56000, 64000, 80000, 96000, 112000, 128000, 144000, 160000, 0},
	}
	mp3SampleRates = map[int][]int{
		1:  {44100, 48000, 32000},
		2:  {22050, 24000, 16000},
		25: {11025, 12000, 8000},
	}
)

func getMP3Duration(r io.ReadSeeker) (float64, error) {
	_, err := r.Seek(0, io.SeekStart)
	if err != nil {
		return 0, err
	}

	size, err := r.Seek(0, io.SeekEnd)
	if err != nil {
		return 0, err
	}
	_, _ = r.Seek(0, io.SeekStart)

	var id3Header [10]byte
	if _, err := io.ReadFull(r, id3Header[:]); err != nil {
		return 0, err
	}

	audioStart := int64(0)
	if string(id3Header[:3]) == "ID3" {
		tagSize := int64(id3Header[6])<<21 | int64(id3Header[7])<<14 | int64(id3Header[8])<<7 | int64(id3Header[9])
		audioStart = 10 + tagSize
	}

	audioEnd := size
	if size > 128 {
		_, _ = r.Seek(size-128, io.SeekStart)
		var id3v1 [3]byte
		if _, err := io.ReadFull(r, id3v1[:]); err == nil && string(id3v1[:]) == "TAG" {
			audioEnd -= 128
		}
	}

	_, _ = r.Seek(audioStart, io.SeekStart)
	buf := make([]byte, 8192)
	n, err := io.ReadFull(r, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return 0, err
	}
	buf = buf[:n]

	for i := 0; i < len(buf)-4; i++ {
		if buf[i] == 0xFF && (buf[i+1]&0xE0) == 0xE0 {
			h := binary.BigEndian.Uint32(buf[i : i+4])
			vBits := (h >> 19) & 3
			var ver int
			switch vBits {
			case 0:
				ver = 25
			case 2:
				ver = 2
			case 3:
				ver = 1
			default:
				continue
			}

			lBits := (h >> 17) & 3
			var layer int
			switch lBits {
			case 1:
				layer = 3
			case 2:
				layer = 2
			case 3:
				layer = 1
			default:
				continue
			}

			brIdx := (h >> 12) & 0x0F
			srIdx := (h >> 10) & 0x03
			if brIdx == 0 || brIdx == 15 || srIdx == 3 {
				continue
			}

			srList := mp3SampleRates[ver]
			if int(srIdx) >= len(srList) {
				continue
			}
			sr := srList[srIdx]

			key := "v2l3"
			if ver == 1 {
				key = "v1l3"
			}
			brList := mp3Bitrates[key]
			if int(brIdx) >= len(brList) {
				continue
			}
			br := brList[brIdx]

			channelMode := (h >> 6) & 3
			samplesPerFrame := 1152
			if ver != 1 {
				samplesPerFrame = 576
			}
			if layer == 1 {
				samplesPerFrame = 384
			}

			xingOffset := 32
			if ver == 1 {
				if channelMode == 3 {
					xingOffset = 17
				} else {
					xingOffset = 32
				}
			} else {
				if channelMode == 3 {
					xingOffset = 9
				} else {
					xingOffset = 17
				}
			}

			headerStart := i + 4 + xingOffset
			if headerStart+12 <= len(buf) {
				tagStr := string(buf[headerStart : headerStart+4])
				if tagStr == "Xing" || tagStr == "Info" {
					flags := binary.BigEndian.Uint32(buf[headerStart+4 : headerStart+8])
					if flags&1 != 0 {
						totalFrames := binary.BigEndian.Uint32(buf[headerStart+8 : headerStart+12])
						duration := float64(totalFrames) * float64(samplesPerFrame) / float64(sr)
						return duration, nil
					}
				}
			}

			vbriStart := i + 4 + 32
			if vbriStart+26 <= len(buf) {
				if string(buf[vbriStart:vbriStart+4]) == "VBRI" {
					totalFrames := binary.BigEndian.Uint32(buf[vbriStart+14 : vbriStart+18])
					duration := float64(totalFrames) * float64(samplesPerFrame) / float64(sr)
					return duration, nil
				}
			}

			if br > 0 {
				audioSize := audioEnd - (audioStart + int64(i))
				if audioSize > 0 {
					duration := float64(audioSize*8) / float64(br)
					return duration, nil
				}
			}
		}
	}

	return 0, fmt.Errorf("unable to determine mp3 duration")
}
