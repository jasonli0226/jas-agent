package core

import (
	"crypto/sha256"
	"sync"
)

// FileStamps holds a content hash of each file as one session last saw it
// through read, write or edit, so a whole-file write can refuse to discard
// a change made since by another session, process or the user. Shell
// writes are not seen. A nil *FileStamps records nothing and reports
// nothing stale.
type FileStamps struct {
	mu   sync.Mutex
	sums map[string][sha256.Size]byte
}

func NewFileStamps() *FileStamps {
	return &FileStamps{sums: map[string][sha256.Size]byte{}}
}

// Record stamps path (resolved) with data, the file's full content.
func (s *FileStamps) Record(path string, data []byte) {
	if s == nil {
		return
	}
	sum := sha256.Sum256(data)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sums[path] = sum
}

// Seen reports whether path has a stamp.
func (s *FileStamps) Seen(path string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.sums[path]
	return ok
}

// Stale reports whether path has a stamp that data does not match.
func (s *FileStamps) Stale(path string, data []byte) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	sum, ok := s.sums[path]
	s.mu.Unlock()
	return ok && sum != sha256.Sum256(data)
}
