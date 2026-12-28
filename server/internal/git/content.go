package git

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"math"
	"unicode/utf8"
)

// decode is content as text; false when it is binary: a NUL byte or invalid UTF-8.
func decode(content []byte) (string, bool) {
	if bytes.IndexByte(content, 0) >= 0 || !utf8.Valid(content) {
		return "", false
	}
	return string(content), true
}

// hash is the lowercase hex SHA-256.
func hash(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// readCapped is all that reader holds; false when that is more than limit bytes. It never holds
// more than the limit in memory.
func readCapped(reader io.Reader, limit uint64) ([]byte, bool, error) {
	content, err := io.ReadAll(io.LimitReader(reader, int64(min(limit, math.MaxInt64-1))+1))
	if err != nil {
		return nil, false, err
	}
	if uint64(len(content)) > limit {
		return nil, false, nil
	}
	return content, true, nil
}

// hashed is a file read once, start to end, so that size, hash and content describe the same
// bytes even while an agent is writing the file.
type hashed struct {
	content []byte

	// fits is false when the file is larger than the limit; content is nil then.
	fits bool
	size uint64
	hash string
}

func readHashed(reader io.Reader, limit uint64) (hashed, error) {
	digest := sha256.New()
	kept, fits, err := readCapped(io.TeeReader(reader, digest), limit)
	if err != nil {
		return hashed{}, err
	}
	read := hashed{content: kept, fits: fits, size: uint64(len(kept))}
	if !fits {
		rest, err := io.Copy(digest, reader)
		if err != nil {
			return hashed{}, err
		}
		read.size = limit + 1 + uint64(rest)
	}
	read.hash = hex.EncodeToString(digest.Sum(nil))
	return read, nil
}
