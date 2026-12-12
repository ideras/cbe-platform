package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"exam-platform/internal/runner"
)

// BlobRef is a stored file that an exam uses; Manifest says that the file is a manifest, so the exam uses what it names too.
type BlobRef struct {
	Hash     string
	Manifest bool
}

// CleanDeleted removes what deleted exams left behind: containers, terminal transcripts, and stored files that no other exam uses.
// What cannot be removed stays listed, and a later call tries it again.
func (m *Manager) CleanDeleted(ctx context.Context) {
	sessions, err := m.opts.Repo.DeletedSessions(ctx)
	if err != nil {
		m.opts.Logger.Error("workspace: listing what deleted exams left", "error", err)
		return
	}
	for _, session := range sessions {
		if err := m.removeDeletedSession(ctx, session); err != nil {
			m.opts.Logger.Error("workspace: removing a deleted exam's session failed; it will be tried again", "session", session, "error", err)
		}
	}
	if err := m.removeDeletedFiles(ctx); err != nil {
		m.opts.Logger.Error("workspace: removing a deleted exam's files failed; it will be tried again", "error", err)
	}
	// The images come after the containers made from them: the runtime keeps an image a container still uses.
	if err := m.removeDeletedImages(ctx); err != nil {
		m.opts.Logger.Error("workspace: removing a deleted exam's images failed; it will be tried again", "error", err)
	}
}

// removeDeletedImages asks the runner to remove the images built for deleted exams. One it cannot remove stays listed and the others go on.
func (m *Manager) removeDeletedImages(ctx context.Context) error {
	images, err := m.opts.Repo.DeletedImages(ctx)
	if err != nil {
		return err
	}
	var failed []error
	for _, image := range images {
		if err := m.opts.Runner.RemoveImage(ctx, image); err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", image, err))
			continue
		}
		if err := m.opts.Repo.ForgetDeletedImage(ctx, image); err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// removeDeletedSession removes the container, its folder and the transcripts of one session of a deleted exam.
func (m *Manager) removeDeletedSession(ctx context.Context, session string) error {
	defer m.lock(session)()
	m.closeRelay(session, "the exam was deleted")
	m.stopRecorder(session)
	if err := m.opts.Runner.Remove(ctx, session); err != nil && !errors.Is(err, runner.ErrNotFound) {
		return fmt.Errorf("the container: %w", err)
	}
	m.setRetired(session, false)
	if m.opts.TranscriptDir != "" && filepath.IsLocal(session) {
		if err := os.RemoveAll(filepath.Join(m.opts.TranscriptDir, session)); err != nil {
			return fmt.Errorf("the transcripts: %w", err)
		}
	}
	return m.opts.Repo.ForgetDeletedSession(ctx, session)
}

// removeDeletedFiles removes the stored files that deleted exams used and no exam uses now.
func (m *Manager) removeDeletedFiles(ctx context.Context) error {
	deleted, err := m.opts.Repo.DeletedBlobs(ctx)
	if err != nil || len(deleted) == 0 {
		return err
	}
	// A file being stored may have the content of one about to be removed, and is not in the database yet: wait for another round.
	done, alone := m.opts.Blobs.exclusive()
	if !alone {
		return nil
	}
	defer done()
	live, err := m.opts.Repo.LiveBlobs(ctx)
	if err != nil {
		return err
	}
	used := map[string]bool{}
	for _, ref := range live {
		named, err := m.opts.Blobs.named(ref)
		if err != nil {
			return err
		}
		used[ref.Hash] = true
		for _, hash := range named {
			used[hash] = true
		}
	}
	// What the manifests name goes before the manifests, so that a round cut short can still read the rest of the names.
	var files, last []string
	for _, ref := range deleted {
		named, err := m.opts.Blobs.named(ref)
		if err != nil {
			return err
		}
		files, last = append(files, named...), append(last, ref.Hash)
	}
	for _, hash := range append(files, last...) {
		if used[hash] {
			continue
		}
		if err := m.opts.Blobs.remove(hash); err != nil {
			return err
		}
	}
	return m.opts.Repo.ForgetDeletedBlobs(ctx, deleted)
}

// named lists the files a manifest names. A file that is not a manifest, and a manifest already removed, name none.
func (b Blobs) named(ref BlobRef) ([]string, error) {
	if !ref.Manifest {
		return nil, nil
	}
	data, err := b.Read(ref.Hash, 64<<20)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("manifest %s: %w", ref.Hash, err)
	}
	var hashes []string
	for _, entry := range manifest.Entries {
		if entry.Hash != "" {
			hashes = append(hashes, entry.Hash)
		}
	}
	return hashes, nil
}
