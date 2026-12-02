// Package streamblock indexes immutable file revisions for verified range reads.
package streamblock

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"io"
)

const Size = 1 << 20
const Threshold = 8 << 20
const PerPage = 1024
const MaxRequest = 16

func Index(ctx context.Context, r io.Reader) (string, []byte, error) {
	full := sha256.New()
	buf := make([]byte, Size)
	var hashes []byte
	for {
		if err := ctx.Err(); err != nil {
			return "", nil, err
		}
		n, err := io.ReadFull(r, buf)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return "", nil, err
		}
		if n > 0 {
			full.Write(buf[:n])
			sum := sha256.Sum256(buf[:n])
			hashes = append(hashes, sum[:]...)
		}
		if err != nil {
			return hex.EncodeToString(full.Sum(nil)), hashes, nil
		}
	}
}

func Save(ctx context.Context, tx *sql.Tx, node, rev string, hashes []byte) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM sync_block_pages WHERE node_id=?", node); err != nil {
		return err
	}
	for page := 0; len(hashes) > 0; page++ {
		n := min(len(hashes), PerPage*sha256.Size)
		if _, err := tx.ExecContext(ctx, "INSERT INTO sync_block_pages(node_id,revision,page,hashes) VALUES (?,?,?,?)", node, rev, page, hashes[:n]); err != nil {
			return err
		}
		hashes = hashes[n:]
	}
	return nil
}
