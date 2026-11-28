package hub

import (
	"crypto/rand"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Shallow-dusty/ssh-launchpad/internal/relay"
	"github.com/Shallow-dusty/ssh-launchpad/internal/ticket"
)

const maxArtifactBytes = 32 << 20
const maxArtifactStorage = 512 << 20

type ArtifactReceipt = relay.ArtifactReceipt

func (s *Server) handleArtifacts(w http.ResponseWriter, r *http.Request) {
	session, name := r.PathValue("session"), r.PathValue("name")
	if !ticket.ValidSessionID(session) || !relay.AllowedArtifact(name) {
		http.NotFound(w, r)
		return
	}
	relative := path.Join("artifacts", session, name)
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		for _, root := range s.sources() {
			file, info, err := openRegular(root, relative)
			if err != nil {
				continue
			}
			defer file.Close()
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Content-Disposition", "attachment; filename="+name)
			http.ServeContent(w, r, name, info.ModTime(), io.NewSectionReader(file, 0, info.Size()))
			return
		}
		http.NotFound(w, r)
		return
	}

	select {
	case s.artifactSlots <- struct{}{}:
		defer func() { <-s.artifactSlots }()
	default:
		w.Header().Set("Retry-After", "2")
		http.Error(w, "artifact uploads are busy", http.StatusServiceUnavailable)
		return
	}

	if r.ContentLength > maxArtifactBytes {
		http.Error(w, "artifact too large; keep local copy", http.StatusRequestEntityTooLarge)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxArtifactBytes+1))
	if err != nil {
		http.Error(w, "cannot read artifact", http.StatusBadRequest)
		return
	}
	if len(body) > maxArtifactBytes {
		http.Error(w, "artifact too large; keep local copy", http.StatusRequestEntityTooLarge)
		return
	}
	if !utf8.Valid(body) || strings.ContainsRune(string(body), '\x00') {
		http.Error(w, "artifacts must be UTF-8 text", http.StatusBadRequest)
		return
	}
	// Legacy senders might leave a token in MSI or diagnostic output.
	body = []byte(relay.ScrubCredentials(string(body)))
	if status := s.storeArtifact(relative, body); status != http.StatusOK {
		http.Error(w, "cannot store artifact", status)
		return
	}
	writeJSON(w, http.StatusOK, ArtifactReceipt{OK: true, Bytes: len(body), SHA256: storedDigest(body), Name: name})
}

func (s *Server) sessionArtifacts(session string) []string {
	result := []string{}
	seen := map[string]bool{}
	for _, root := range s.sources() {
		entries, err := fs.ReadDir(root.FS(), path.Join("artifacts", session))
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !seen[entry.Name()] && relay.AllowedArtifact(entry.Name()) && entry.Type().IsRegular() {
				result = append(result, entry.Name())
				seen[entry.Name()] = true
			}
		}
	}
	slices.Sort(result)
	return result
}

func (s *Server) storeArtifact(relative string, body []byte) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.data.MkdirAll("artifacts", 0o700); err != nil {
		return http.StatusInternalServerError
	}
	dir := path.Dir(relative)
	entries, err := fs.ReadDir(s.data.FS(), "artifacts")
	if err != nil {
		return http.StatusInternalServerError
	}
	_, exists := s.data.Lstat(dir)
	if os.IsNotExist(exists) && len(entries) >= maxSessions {
		return http.StatusInsufficientStorage
	}
	var total int64
	err = fs.WalkDir(s.data.FS(), "artifacts", func(name string, d fs.DirEntry, visitErr error) error {
		if visitErr != nil || d.IsDir() {
			return visitErr
		}
		info, e := d.Info()
		if e != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("invalid artifact storage entry")
		}
		if name != relative {
			total += info.Size()
		}
		return nil
	})
	if err != nil {
		return http.StatusInternalServerError
	}
	if total+int64(len(body)) > maxArtifactStorage {
		return http.StatusInsufficientStorage
	}
	if err := s.data.MkdirAll(dir, 0o700); err != nil {
		return http.StatusInternalServerError
	}
	var random [12]byte
	if _, err := rand.Read(random[:]); err != nil {
		return http.StatusInternalServerError
	}
	tempPath := path.Join(dir, fmt.Sprintf(".upload-%x", random))
	file, err := s.data.OpenFile(tempPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return http.StatusInternalServerError
	}
	defer s.data.Remove(tempPath)
	_, err = file.Write(body)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil || s.data.Rename(tempPath, relative) != nil {
		return http.StatusInternalServerError
	}
	s.changedLocked()
	return http.StatusOK
}
