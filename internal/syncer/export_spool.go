package syncer

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path"
)

// spoolFile is scratch space for a writer that must remember something that grows with the export (the attachments zip's index,
// which is written last). It lives in the person's folder of the export directory, opened through the os.Root like the export
// itself (EXP-4), and is removed when the writer is done or the export fails.
type spoolFile struct {
	*os.File
	root *os.Root
	rel  string
}

// Discard closes the file and removes it.
func (s *spoolFile) Discard() {
	_ = s.File.Close()
	_ = s.root.Remove(s.rel)
}

// spool opens a scratch file for a person's export. The name is made by the application.
func (e *Exports) spool(userID int64) func() (*spoolFile, error) {
	return func() (*spoolFile, error) {
		var rnd [8]byte
		_, _ = rand.Read(rnd[:])
		rel := path.Join(userDir(userID), ".spool-"+hex.EncodeToString(rnd[:]))
		f, err := e.root.OpenFile(rel, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
		if err != nil {
			return nil, err
		}
		return &spoolFile{File: f, root: e.root, rel: rel}, nil
	}
}

// aborter is implemented by writers that hold something to release when the export fails.
type aborter interface{ abort() }
