package videoresult

import (
	"encoding/binary"
	"io"
)

// Source workers explicitly write soundfile WAV / PCM_16. Validate the RIFF
// structure, not just a MIME label or magic prefix. Ancillary chunks are allowed;
// their sizes are bounded by the already limited original and never allocated.
func validateLocalWAV(r io.ReaderAt, size int64) error {
	bad := func() error { return problem("local_wav_invalid") }
	if size < 44 {
		return bad()
	}
	var head [40]byte
	if _, e := r.ReadAt(head[:12], 0); e != nil || string(head[:4]) != "RIFF" || string(head[8:12]) != "WAVE" || int64(binary.LittleEndian.Uint32(head[4:8]))+8 != size {
		return bad()
	}
	var format, data bool
	var align uint16
	chunks := 0
	for pos := int64(12); pos < size; {
		chunks++
		// Source's PCM16 writer emits only a few chunks. Bound pathological
		// zero-length ancillary chunk chains independently of the media limit.
		if chunks > 4096 {
			return bad()
		}
		if size-pos < 8 {
			return bad()
		}
		if _, e := r.ReadAt(head[:8], pos); e != nil {
			return bad()
		}
		kind := string(head[:4])
		count := int64(binary.LittleEndian.Uint32(head[4:8]))
		pos += 8
		if count > size-pos {
			return bad()
		}
		switch kind {
		case "fmt ":
			if format || data || count < 16 {
				return bad()
			}
			format = true
			if _, e := r.ReadAt(head[:16], pos); e != nil {
				return bad()
			}
			channels := binary.LittleEndian.Uint16(head[2:4])
			rate := binary.LittleEndian.Uint32(head[4:8])
			byteRate := binary.LittleEndian.Uint32(head[8:12])
			align = binary.LittleEndian.Uint16(head[12:14])
			if binary.LittleEndian.Uint16(head[:2]) != 1 || binary.LittleEndian.Uint16(head[14:16]) != 16 || channels == 0 || uint32(channels)*2 != uint32(align) || rate == 0 || uint64(rate)*uint64(align) != uint64(byteRate) {
				return bad()
			}
		case "data":
			if !format || data || count == 0 || count%int64(align) != 0 {
				return bad()
			}
			data = true
		}
		pos += count + (count & 1)
		if pos > size {
			return bad()
		}
	}
	if !format || !data {
		return bad()
	}
	return nil
}
