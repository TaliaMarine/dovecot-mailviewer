package syncer

import (
	"archive/zip"
	"fmt"
	"io"
	"sort"
	"strings"
)

// Maildir zip (docs/spec/09 §1, EXP-7): every folder of the selection is a directory holding the three Maildir directories,
// cur, new and tmp, and the messages byte for byte as the server has them. A folder "Archive/2024" is the directory
// Archive/2024/, with its own cur/new/tmp, so the folder structure is the one of the mail server (not Maildir++'s dotted names,
// which a zip reader would show as hidden folders). The flags of the message are in the filename, as the Maildir info
// ":2,FS": D draft, F flagged, R replied, S seen, T deleted, in that order. A message that is unread and has no other flag
// is in new/, with no info, as the Maildir specification has it; every other message is in cur/.

type maildirExport struct {
	zw   *zip.Writer
	dirs map[string]string // folder name -> its directory in the zip
	used map[string]bool   // directories taken, lower case
}

func newMaildir(w io.Writer) *maildirExport {
	return &maildirExport{zw: zip.NewWriter(w), dirs: map[string]string{}, used: map[string]bool{}}
}

// maildirFlags turns IMAP system flags into the Maildir letters, in the order the specification asks for.
func maildirFlags(flags []string) (letters string, seen bool) {
	var l []string
	for _, f := range flags {
		switch strings.ToLower(f) {
		case `\draft`:
			l = append(l, "D")
		case `\flagged`:
			l = append(l, "F")
		case `\answered`:
			l = append(l, "R")
		case `\seen`:
			l = append(l, "S")
			seen = true
		case `\deleted`:
			l = append(l, "T")
		}
	}
	sort.Strings(l)
	return strings.Join(l, ""), seen
}

// folderComponent makes one level of a folder name safe as a directory name in a zip. The three names Maildir uses for itself
// cannot be the name of a subfolder.
func folderComponent(s string) string {
	s = strings.Map(func(c rune) rune {
		if c < ' ' || c == 0x7f || strings.ContainsRune(`/\:*?"<>|`, c) {
			return '_'
		}
		return c
	}, s)
	s = strings.TrimRight(strings.TrimSpace(s), ". ")
	s = strings.TrimLeft(s, ".")
	switch s {
	case "":
		return "_"
	case "cur", "new", "tmp":
		return "_" + s
	}
	if r := []rune(s); len(r) > 80 {
		s = strings.TrimRight(string(r[:80]), ". ")
	}
	return s
}

// dirFor is the directory of a folder, made on first use together with cur, new and tmp.
func (m *maildirExport) dirFor(r exportRow) (string, error) {
	if d, ok := m.dirs[r.Mailbox]; ok {
		return d, nil
	}
	parts := []string{r.Mailbox}
	if r.Delimiter != "" {
		parts = strings.Split(r.Mailbox, r.Delimiter)
	}
	for i := range parts {
		parts[i] = folderComponent(parts[i])
	}
	base := strings.Join(parts, "/")
	dir := base
	for i := 2; m.used[strings.ToLower(dir)]; i++ {
		dir = fmt.Sprintf("%s~%d", base, i)
	}
	m.used[strings.ToLower(dir)] = true
	m.dirs[r.Mailbox] = dir
	for _, sub := range []string{"cur", "new", "tmp"} {
		if _, err := m.zw.CreateHeader(&zip.FileHeader{Name: dir + "/" + sub + "/", Method: zip.Store}); err != nil {
			return "", err
		}
	}
	return dir, nil
}

// maildirName is where a message goes in its folder's directory.
func maildirName(r exportRow) string {
	unique := fmt.Sprintf("%d.M%d.franking", r.ReceivedAt.Unix(), r.ID)
	letters, seen := maildirFlags(r.Flags)
	if !seen && letters == "" {
		return "new/" + unique
	}
	return "cur/" + unique + ":2," + letters
}

func (m *maildirExport) add(r exportRow, raw []byte) error {
	dir, err := m.dirFor(r)
	if err != nil {
		return err
	}
	w, err := m.zw.CreateHeader(&zip.FileHeader{Name: dir + "/" + maildirName(r), Method: zip.Deflate, Modified: r.ReceivedAt})
	if err != nil {
		return err
	}
	_, err = w.Write(raw) // byte for byte what the server holds, as for the .eml files (EXP-2)
	return err
}

func (m *maildirExport) close() error { return m.zw.Close() }
