package rules

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/x-mesh/gk/internal/git"
)

// BlobReaderMax is the largest blob a BlobReader reads. It reads the
// post-image of a YAML file whose hunk mentions a password, and a larger
// YAML file is generated data rather than configuration.
const BlobReaderMax = 4 << 20

// BlobReader reads the blobs that a scan of a patch asks for by the ids in
// the patch's index lines. A blob that is missing (a partial clone), that
// the id does not name alone, or that is larger than BlobReaderMax is
// skipped and counted. A git process that fails stops the reads, and Err
// returns its error: content that could not be read is not reported clean.
//
// A BlobReader is not safe for concurrent use.
type BlobReader struct {
	ctx     context.Context
	runner  git.Runner
	skipped int
	err     error
}

// NewBlobReader returns a BlobReader that runs git through runner.
func NewBlobReader(ctx context.Context, runner git.Runner) *BlobReader {
	return &BlobReader{ctx: ctx, runner: runner}
}

// Read returns the content of the blob id, or false when it is skipped.
func (b *BlobReader) Read(id string) (string, bool) {
	if b.err != nil {
		return "", false
	}
	stream, ok := b.runner.(git.Streamer)
	if !ok || strings.Trim(id, "0") == "" {
		b.skipped++
		return "", false
	}
	var out bytes.Buffer
	if err := stream.Stream(b.ctx, strings.NewReader(id+"\n"), &out, "cat-file", "--batch-check"); err != nil {
		b.err = fmt.Errorf("secret_patterns: read blob %s: %w", id, err)
		return "", false
	}
	// "<oid> blob <size>", or "<id> missing" and "<id> ambiguous".
	f := strings.Fields(out.String())
	if len(f) != 3 || f[1] != "blob" {
		b.skipped++
		return "", false
	}
	size, err := strconv.ParseInt(f[2], 10, 64)
	if err != nil || size > BlobReaderMax {
		b.skipped++
		return "", false
	}
	data, _, err := b.runner.Run(b.ctx, "cat-file", "blob", f[0])
	if err != nil {
		b.err = fmt.Errorf("secret_patterns: read blob %s: %w", f[0], err)
		return "", false
	}
	return string(data), true
}

// Skipped returns how many blobs Read skipped.
func (b *BlobReader) Skipped() int { return b.skipped }

// Err returns the error of the git process that stopped the reads, or nil.
func (b *BlobReader) Err() error { return b.err }
