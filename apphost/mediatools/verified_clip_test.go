package mediatools

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestEnvelopeCorrelationMatchesProvider(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-audio-correlation.json")
	if err != nil {
		t.Fatal(err)
	}
	var corpus struct {
		Cases []struct {
			Name        string
			Left, Right []float64
			Expected    float64
		}
	}
	if json.Unmarshal(raw, &corpus) != nil || len(corpus.Cases) < 160 {
		t.Fatal("invalid numerical provider corpus")
	}
	for _, row := range corpus.Cases {
		t.Run(row.Name, func(t *testing.T) {
			got := envelopeCorrelation(row.Left, row.Right)
			if math.Abs(got-row.Expected) > 1e-12 {
				t.Fatal("content correlation differs", got, row.Expected)
			}
		})
	}
}
func TestVerifiedAACContentTimingDigestAndCancellation(t *testing.T) {
	tools := Discover()
	if tools.FFmpeg == "" || tools.FFprobe == "" {
		t.Skip("native codec fixture unavailable")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	const samples = 16000 * 3
	data := make([]byte, 44+2*samples)
	copy(data, "RIFF")
	binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8))
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:], 16)
	binary.LittleEndian.PutUint16(data[20:], 1)
	binary.LittleEndian.PutUint16(data[22:], 1)
	binary.LittleEndian.PutUint32(data[24:], 16000)
	binary.LittleEndian.PutUint32(data[28:], 32000)
	binary.LittleEndian.PutUint16(data[32:], 2)
	binary.LittleEndian.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:], 2*samples)
	for i := range samples {
		seconds := float64(i) / 16000
		amplitude := 0.3 + 0.2*math.Sin(2*math.Pi*3*seconds)
		value := int16(20000 * amplitude * math.Sin(2*math.Pi*440*seconds))
		binary.LittleEndian.PutUint16(data[44+2*i:], uint16(value))
	}
	path := filepath.Join(root, "original.wav")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	original, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer original.Close()
	original.Seek(7, io.SeekStart)
	clip, err := tools.VerifiedAACClip(context.Background(), original, root, 500, 2500, 50, 0.9)
	if err != nil {
		t.Fatal(err)
	}
	offset, _ := original.Seek(0, io.SeekCurrent)
	if offset != 7 {
		t.Fatal("caller original offset changed")
	}
	raw, err := io.ReadAll(clip.File)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if clip.Bytes != int64(len(raw)) || clip.SHA != hex.EncodeToString(sum[:]) || clip.Difference > 50 || clip.Correlation < 0.9 || clip.Duration < 1950 || clip.Duration > 2050 {
		t.Fatal("verified audio receipt differs")
	}
	output := clip.File.Name()
	if err := clip.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatal("private output survived close")
	}
	current, err := os.ReadFile(path)
	if err != nil || sha256.Sum256(current) != sha256.Sum256(data) {
		t.Fatal("original was modified")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if result, err := tools.VerifiedAACClip(cancelled, original, root, 500, 2500, 50, 0.9); err == nil || result != nil {
		t.Fatal("cancelled cut returned output")
	}
	if result, err := tools.VerifiedAACClip(context.Background(), original, root, 100, 100, 50, 0.9); err == nil || result != nil {
		t.Fatal("empty interval cut accepted")
	}
}
func TestPCMEnvelopeWindowAndSignedSamples(t *testing.T) {
	raw := make([]byte, 320*2+5)
	for i := range 160 {
		binary.LittleEndian.PutUint16(raw[i*2:], uint16(32768))
		binary.LittleEndian.PutUint16(raw[320+i*2:], 16384)
	}
	result := pcmEnvelope(raw)
	if len(result) != 2 || result[0] != 1 || result[1] != 0.5 {
		t.Fatal("RMS window or signed PCM differs", result)
	}
}
