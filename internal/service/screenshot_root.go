package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"runtime"
	"time"
)

const screenshotOwnerFile = ".exam-platform-owner"

// claimRoot binds the screenshot folder to this database: it must be private, and hold this database's ownership marker. A
// folder no database owns yet gets the marker, and must be empty.
func (s *Screenshots) claimRoot() error {
	info, err := s.root.Stat(".")
	if err != nil {
		return err
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("screenshot root must be private (chmod 700)")
	}
	marker, err := s.ownerMarker()
	if err != nil {
		return err
	}
	if _, err := s.root.Lstat(screenshotOwnerFile); errors.Is(err, fs.ErrNotExist) {
		if err := s.markOwner(marker); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	return s.checkOwner(marker)
}

// ownerMarker is what the ownership marker of a folder this database owns holds.
func (s *Screenshots) ownerMarker() ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var id string
	if err := s.repository.WithScreenshotTransaction(ctx, func(tx ScreenshotTransaction) error { var err error; id, err = tx.ScreenshotStoreID(ctx); return err }); err != nil {
		return nil, err
	}
	if len(id) != 32 {
		return nil, fmt.Errorf("invalid screenshot store identity")
	}
	return []byte("exam-platform screenshots v1\n" + id + "\n"), nil
}

// markOwner writes marker in a folder no database owns yet, which must be empty.
func (s *Screenshots) markOwner(marker []byte) error {
	dir, err := s.root.Open(".")
	if err != nil {
		return err
	}
	entries, err := dir.ReadDir(1)
	dir.Close()
	if err != nil && err != io.EOF {
		return err
	}
	if len(entries) > 0 {
		return fmt.Errorf("unowned screenshot root is not empty; audit it and choose a private empty directory")
	}
	file, err := s.root.OpenFile(screenshotOwnerFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(marker)
	syncErr := file.Sync()
	closeErr := file.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return err
	}
	return s.syncDirectory(".")
}

// checkOwner refuses a folder whose ownership marker is not a file holding marker: another database's folder.
func (s *Screenshots) checkOwner(marker []byte) error {
	owner, err := s.root.Lstat(screenshotOwnerFile)
	if err != nil {
		return err
	}
	if !owner.Mode().IsRegular() {
		return fmt.Errorf("invalid screenshot ownership marker")
	}
	file, err := s.root.Open(screenshotOwnerFile)
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 129))
	if err != nil {
		return err
	}
	if string(data) != string(marker) {
		return fmt.Errorf("screenshot directory belongs to another database; do not mix image roots")
	}
	return nil
}
