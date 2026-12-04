package archiveio

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

func TestReceiveVerifiesCompletePrivateTransferAndRejectsBadReceipts(t *testing.T) {
	const body = "actual archive bytes"
	sum := sha256.Sum256([]byte(body))
	digest := hex.EncodeToString(sum[:])
	file, err := Receive(context.Background(), strings.NewReader(body), int64(len(body)), digest, 100)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(file.Name())
	defer file.Close()
	info, _ := file.Stat()
	if info.Mode().Perm()&0077 != 0 {
		t.Fatal("public temporary file")
	}
	got, err := Digest(context.Background(), file)
	if err != nil || got != digest {
		t.Fatal(got, err)
	}
	data, _ := io.ReadAll(file)
	if string(data) != body {
		t.Fatal("incorrect seek position or body")
	}
	for _, input := range []string{body[:len(body)-1], body + "extra", "wrong archive bytes!"} {
		if f, err := Receive(context.Background(), strings.NewReader(input), int64(len(body)), digest, 100); err == nil || f != nil {
			t.Fatal("bad bytes accepted")
		}
	}
	for _, size := range []int64{-1, 101} {
		if f, err := Receive(context.Background(), strings.NewReader(body), size, digest, 100); err == nil || f != nil {
			t.Fatal("invalid size accepted")
		}
	}
	if f, err := Receive(context.Background(), strings.NewReader(body), int64(len(body)), strings.Repeat("x", 64), 100); err == nil || f != nil {
		t.Fatal("invalid digest accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if f, err := Receive(ctx, strings.NewReader(body), int64(len(body)), digest, 100); !errors.Is(err, context.Canceled) || f != nil {
		t.Fatal(err)
	}
}
