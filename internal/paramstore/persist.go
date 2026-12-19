package paramstore

import (
	"encoding/csv"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// UpsertPersist updates memory and rewrites the entire parameters CSV atomically.
func (s *Store) UpsertPersist(csvPath string, rec *ParameterRecord) error {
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
		return fmt.Errorf("parameters csv path is empty")
	}
	return writeParametersCSVUnlocked(csvPath, s)
}

// DeletePersist removes a parameter in the request region and rewrites the CSV.
func (s *Store) DeletePersist(csvPath, nameOrARN, requestRegion string) (bool, error) {
	if s == nil {
		return false, fmt.Errorf("nil store")
	}
	if strings.TrimSpace(csvPath) == "" {
		return false, fmt.Errorf("parameters csv path is empty")
	}
	name, arnR := NameAndRegionFromID(nameOrARN)
	if name == "" {
		return false, nil
	}
	if arnR != "" && !strings.EqualFold(NormalizeRegion(arnR), NormalizeRegion(requestRegion)) {
		return false, nil
	}
	rr := NormalizeRegion(requestRegion)
	s.mu.Lock()
	defer s.mu.Unlock()
	k := regionNameKey(rr, name)
	if _, ok := s.byKey[k]; !ok {
		return false, nil
	}
	delete(s.byKey, k)
	return true, writeParametersCSVUnlocked(csvPath, s)
}

// ReplaceTagsPersist sets tags for an existing parameter and rewrites the CSV.
func (s *Store) ReplaceTagsPersist(csvPath, nameOrARN, requestRegion string, tags map[string]string) error {
	if s == nil {
		return fmt.Errorf("nil store")
	}
	rec := s.LookupInRegion(nameOrARN, requestRegion)
	if rec == nil {
		return errParameterNotFound
	}
	rec.Tags = maps.Clone(tags)
	return s.UpsertPersist(csvPath, rec)
}

// AddTagsPersist merges tags onto an existing parameter and rewrites the CSV.
func (s *Store) AddTagsPersist(csvPath, nameOrARN, requestRegion string, tags map[string]string) error {
	rec := s.LookupInRegion(nameOrARN, requestRegion)
	if rec == nil {
		return errParameterNotFound
	}
	if rec.Tags == nil {
		rec.Tags = make(map[string]string)
	}
	for k, v := range tags {
		if strings.TrimSpace(k) == "" {
			continue
		}
		rec.Tags[k] = v
	}
	return s.UpsertPersist(csvPath, rec)
}

// RemoveTagsPersist deletes tag keys from an existing parameter and rewrites the CSV.
func (s *Store) RemoveTagsPersist(csvPath, nameOrARN, requestRegion string, keys []string) error {
	rec := s.LookupInRegion(nameOrARN, requestRegion)
	if rec == nil {
		return errParameterNotFound
	}
	for _, k := range keys {
		delete(rec.Tags, k)
	}
	return s.UpsertPersist(csvPath, rec)
}

// ErrParameterNotFound is returned when a tag or delete operation targets a missing parameter.
var errParameterNotFound = fmt.Errorf("parameter not found")

// IsParameterNotFound reports whether err is a missing-parameter error.
func IsParameterNotFound(err error) bool {
	return err != nil && err.Error() == errParameterNotFound.Error()
}

func writeParametersCSVUnlocked(path string, s *Store) error {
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
	tmp, err := os.CreateTemp(dir, "parameters-*.csv.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	w := csv.NewWriter(tmp)
	_ = w.Write([]string{"name", "region", "value", "type", "version", "lastModified", "description", "dataType", "tier", "allowedPattern", "keyId", "tags"})
	for _, k := range keys {
		r := s.byKey[k]
		if r == nil {
			continue
		}
		row := []string{
			r.Name,
			r.Region,
			r.Value,
			r.Type,
			fmt.Sprintf("%d", r.Version),
			r.LastModified.UTC().Format(time.RFC3339Nano),
			r.Description,
			r.DataType,
			r.Tier,
			r.AllowedPattern,
			r.KeyID,
			formatTagsCSV(r.Tags),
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
