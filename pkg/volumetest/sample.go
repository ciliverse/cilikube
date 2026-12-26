// Package volumetest exercises a mounted test PVC without accessing the
// Kubernetes API. Only a timestamp and a digest leave the volume.
package volumetest

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"
)

const marker = ".cilikube-drill.json"

type Receipt struct {
	SampleAt  time.Time `json:"sampleAt"`
	SHA256    string    `json:"sha256"`
	ReadWrite bool      `json:"readWrite"`
}
type sample struct {
	At    time.Time `json:"at"`
	Nonce string    `json:"nonce"`
}

func (r Receipt) Valid() bool {
	b, err := hex.DecodeString(r.SHA256)
	return err == nil && len(b) == sha256.Size && !r.SampleAt.IsZero()
}

func writeNew(root *os.Root, name string, data []byte) error {
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

func Check(dir string, seed bool) (Receipt, error) {
	var result Receipt
	root, err := os.OpenRoot(dir)
	if err != nil {
		return result, err
	}
	defer root.Close()
	if seed {
		value, _ := json.Marshal(sample{time.Now().UTC().Truncate(time.Microsecond), rand.Text()})
		if err = writeNew(root, marker, value); err != nil {
			return result, err
		}
	}
	info, err := root.Lstat(marker)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1024 {
		return result, errors.New("missing or invalid sample file")
	}
	f, err := root.Open(marker)
	if err != nil {
		return result, err
	}
	payload, err := io.ReadAll(io.LimitReader(f, 1025))
	err = errors.Join(err, f.Close())
	if err != nil {
		return result, err
	}
	var content sample
	if len(payload) > 1024 || json.Unmarshal(payload, &content) != nil || content.At.IsZero() || content.Nonce == "" {
		return result, errors.New("unreadable sample")
	}
	sum := sha256.Sum256(payload)
	result = Receipt{SampleAt: content.At, SHA256: hex.EncodeToString(sum[:])}
	// A new, unrelated path proves that a read-only mount didn't pass the test.
	name := ".cilikube-probe-" + rand.Text()
	token := rand.Text()
	if err = writeNew(root, name, []byte(token)); err != nil {
		return result, err
	}
	b, err := root.ReadFile(name)
	err = errors.Join(err, root.Remove(name))
	if err != nil {
		return result, err
	}
	if string(b) != token {
		return result, errors.New("read after write mismatch")
	}
	result.ReadWrite = true
	return result, nil
}
