package secretstore

import (
	"crypto/rand"
	"encoding/csv"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// NewRandomVersionID is a new opaque version id (AWS uses UUID-like strings).
func NewRandomVersionID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return DefaultVersionID(fmt.Sprint(time.Now().UnixNano()))
	}
	return strings.ToUpper(hex.EncodeToString(b))
}

// UpsertPersist sets or updates a secret in memory and rewrites the entire secrets CSV (atomic replace).
func (s *Store) UpsertPersist(csvPath string, rec *SecretRecord) error {
	if s == nil {
		return fmt.Errorf("nil store")
	}
	if rec == nil || strings.TrimSpace(rec.Name) == "" {
		return fmt.Errorf("name is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.putLocked(rec)
	if strings.TrimSpace(csvPath) == "" {
		return fmt.Errorf("secrets csv path is empty")
	}
	return writeSecretsCSVUnlocked(csvPath, s)
}

// DeletePersist removes a secret in the request region and rewrites the CSV.
func (s *Store) DeletePersist(csvPath, secretID, requestRegion string) (bool, error) {
	if s == nil {
		return false, fmt.Errorf("nil store")
	}
	if strings.TrimSpace(csvPath) == "" {
		return false, fmt.Errorf("secrets csv path is empty")
	}
	name := ParseNameFromSecretID(secretID)
	if name == "" {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := regionStorageKey(requestRegion, name)
	if _, ok := s.byKey[k]; !ok {
		return false, nil
	}
	delete(s.byKey, k)
	return true, writeSecretsCSVUnlocked(csvPath, s)
}

func writeSecretsCSVUnlocked(path string, s *Store) error {
	keys := make([]string, 0, len(s.byKey))
	for k := range s.byKey {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	dir := filepath.Dir(path)
	if dir == "" {
		dir = "."
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "secrets-*.csv.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	w := csv.NewWriter(tmp)
	_ = w.Write([]string{"name", "region", "secretString", "createdDate", "versionId", "description", "kmsKeyId", "tags", "resourcePolicy", "lastChangedDate"})
	for _, k := range keys {
		r := s.byKey[k]
		if r == nil {
			continue
		}
		changed := r.LastChangedDate
		if changed.IsZero() {
			changed = r.CreatedDate
		}
		row := []string{
			r.Name,
			r.Region,
			r.SecretString,
			r.CreatedDate.UTC().Format(time.RFC3339Nano),
			r.VersionID,
			r.Description,
			r.KmsKeyID,
			formatTagsCSV(r.Tags),
			r.ResourcePolicy,
			changed.UTC().Format(time.RFC3339Nano),
		}
		if err := w.Write(row); err != nil {
			_ = tmp.Close()
			return err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}
