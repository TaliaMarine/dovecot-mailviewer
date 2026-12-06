package store

import "io/fs"

func mustSub() fs.FS {
	sub, err := fs.Sub(migrationsFS, "migrations")
	if err != nil {
		panic(err) // the directory is embedded at compile time
	}
	return sub
}
