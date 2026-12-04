package filebrowser

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"testing"
)

func TestArchiveBoundsActualHeaderCountEvenWhenEndCountIsForged(t *testing.T) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for i := 0; i < 5001; i++ {
		z.Create(fmt.Sprintf("%04d", i))
	}
	z.Close()
	data := b.Bytes()
	end := len(data) - 22
	binary.LittleEndian.PutUint16(data[end+8:], 1)
	binary.LittleEndian.PutUint16(data[end+10:], 1)
	if _, err := ArchiveImport(context.Background(), importTestID, nil, bytes.NewReader(data), int64(len(data))); err == nil {
		t.Fatal("forged unbounded central directory accepted")
	}
}
func TestBoundedArchiveRetainsSmallZIP64Support(t *testing.T) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	w, _ := z.Create("原件.txt")
	w.Write([]byte("zip64 original"))
	z.Close()
	raw := b.Bytes()
	end := len(raw) - 22
	large := make([]byte, 56)
	put32 := binary.LittleEndian.PutUint32
	put64 := binary.LittleEndian.PutUint64
	put32(large, 0x06064b50)
	put64(large[4:], 44)
	binary.LittleEndian.PutUint16(large[12:], 45)
	binary.LittleEndian.PutUint16(large[14:], 45)
	put64(large[24:], 1)
	put64(large[32:], 1)
	put64(large[40:], uint64(binary.LittleEndian.Uint32(raw[end+12:])))
	put64(large[48:], uint64(binary.LittleEndian.Uint32(raw[end+16:])))
	locator := make([]byte, 20)
	put32(locator, 0x07064b50)
	put64(locator[8:], uint64(end))
	put32(locator[16:], 1)
	eocd := append([]byte(nil), raw[end:]...)
	binary.LittleEndian.PutUint16(eocd[8:], 0xffff)
	binary.LittleEndian.PutUint16(eocd[10:], 0xffff)
	put32(eocd[12:], 0xffffffff)
	put32(eocd[16:], 0xffffffff)
	data := append(append(append(append([]byte(nil), raw[:end]...), large...), locator...), eocd...)
	batch, err := ArchiveImport(context.Background(), importTestID, nil, bytes.NewReader(data), int64(len(data)))
	if err != nil || len(batch.Members) != 1 {
		t.Fatal(batch, err)
	}
}
