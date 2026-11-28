package components

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Shallow-dusty/ssh-launchpad/internal/verifieddownload"
)

const maxAssetBytes = 256 << 20

type Progress func(received, total int64)

type Acquired struct {
	Path      string `json:"path"`
	FromCache bool   `json:"fromCache"`
}

func validAssetForFetch(a Artifact) bool {
	digest, err := hex.DecodeString(a.SHA256)
	return err == nil && len(digest) == sha256.Size && a.Bytes > 0 && a.Bytes <= maxAssetBytes && assetName.MatchString(a.Name)
}

// Acquire always returns a private verified staging copy; it never passes a
// caller-owned offline file directly to the privileged installer.
func Acquire(ctx context.Context, a Artifact, offlineDir string, retries int, progress Progress) (Acquired, func(), error) {
	cleanupNone := func() {}
	if !validAssetForFetch(a) {
		return Acquired{}, cleanupNone, errors.New("invalid pinned component artifact descriptor")
	}
	stage, err := os.MkdirTemp("", "ssh-launchpad-component-")
	if err != nil {
		return Acquired{}, cleanupNone, err
	}
	cleanup := func() { _ = os.RemoveAll(stage) }
	destination := filepath.Join(stage, a.Name)
	result := Acquired{Path: destination}
	if offlineDir != "" {
		err = copyCached(ctx, a, offlineDir, destination, progress)
		if err == nil {
			result.FromCache = true
			return result, cleanup, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			cleanup()
			return Acquired{}, cleanupNone, fmt.Errorf("offline component %s: %w", a.Name, err)
		}
	}
	downloadCtx, cancel := context.WithTimeout(ctx, 8*time.Minute)
	defer cancel()
	if err := verifieddownload.DownloadVerified(downloadCtx, verifieddownload.DownloadRequest{
		URL: a.URL, Output: destination, SHA256: a.SHA256, Retries: retries, MaxBytes: a.Bytes,
	}, progress); err != nil {
		cleanup()
		return Acquired{}, cleanupNone, err
	}
	if info, err := os.Stat(destination); err != nil || info.Size() != a.Bytes {
		cleanup()
		return Acquired{}, cleanupNone, errors.New("official component size did not match catalog")
	}
	return result, cleanup, nil
}

// Cache installs nothing. It publishes only verified files already in the
// chosen directory or an exclusive link to a newly verified artifact.
func Cache(ctx context.Context, a Artifact, dir string, progress Progress) (Acquired, error) {
	if !validAssetForFetch(a) || strings.TrimSpace(dir) == "" {
		return Acquired{}, errors.New("cache requires a directory and a pinned component artifact")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Acquired{}, err
	}
	stage, err := os.MkdirTemp(dir, ".slp-cache-")
	if err != nil {
		return Acquired{}, err
	}
	defer os.RemoveAll(stage)
	temp := filepath.Join(stage, a.Name)
	output := filepath.Join(dir, a.Name)
	err = copyCached(ctx, a, dir, "", progress)
	if err == nil {
		return Acquired{Path: output, FromCache: true}, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return Acquired{}, fmt.Errorf("cache %s: %w", a.Name, err)
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Minute)
	defer cancel()
	if err := verifieddownload.DownloadVerified(ctx, verifieddownload.DownloadRequest{
		URL: a.URL, Output: temp, SHA256: a.SHA256, Retries: 2, MaxBytes: a.Bytes,
	}, progress); err != nil {
		return Acquired{}, err
	}
	info, err := os.Stat(temp)
	if err != nil || info.Size() != a.Bytes {
		return Acquired{}, errors.New("cached component size did not match catalog")
	}
	if err := os.Link(temp, output); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return Acquired{}, err
		}
		if err := copyCached(ctx, a, dir, "", nil); err != nil {
			return Acquired{}, err
		}
		return Acquired{Path: output, FromCache: true}, nil
	}
	return Acquired{Path: output}, nil
}

func copyCached(ctx context.Context, a Artifact, dir, dest string, progress Progress) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Lstat(a.Name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != a.Bytes {
		return errors.New("cache entry is not a regular file of the pinned size")
	}
	file, err := root.Open(a.Name)
	if err != nil {
		// A file already observed in the cache is never treated as missing.
		return errors.New("cache entry could not be opened")
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		return errors.New("cache entry changed while opening")
	}
	hash := sha256.New()
	var output io.Writer = hash
	var copyFile *os.File
	if dest != "" {
		// #nosec G304 -- dest is owned by a newly created private staging directory.
		copyFile, err = os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		defer copyFile.Close()
		output = io.MultiWriter(hash, copyFile)
	}
	reader := &copyProgress{ctx: ctx, reader: io.LimitReader(file, a.Bytes+1), total: a.Bytes, report: progress}
	n, err := io.Copy(output, reader)
	if err != nil {
		return err
	}
	if n != a.Bytes || hex.EncodeToString(hash.Sum(nil)) != a.SHA256 {
		return errors.New("SHA-256 mismatch; move the invalid cache entry aside before retrying")
	}
	if copyFile != nil {
		return copyFile.Sync()
	}
	return nil
}

type copyProgress struct {
	ctx    context.Context
	reader io.Reader
	report Progress
	total  int64
	n      int64
}

func (r *copyProgress) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.reader.Read(p)
	r.n += int64(n)
	if r.report != nil {
		r.report(r.n, r.total)
	}
	return n, err
}
