package s3buckets

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Tag is one S3 bucket tag.
type Tag struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type bucketTagsFile struct {
	Tags []Tag `json:"tags"`
}

var tagsMu sync.Mutex

func (m *Manager) tagFilePath(region, bucket string) (string, error) {
	if !IsValidRegionSegment(NormalizeRegion(region)) {
		return "", ErrInvalidRegion
	}
	if !IsValidBucketName(bucket) {
		return "", ErrInvalidBucketName
	}
	if m == nil || m.Root == "" {
		return "", errors.New("s3: empty root")
	}
	r := NormalizeRegion(region)
	return filepath.Join(m.Root, ".s3-tags", r, bucket+".json"), nil
}

func (m *Manager) loadBucketTags(region, bucket string) ([]Tag, error) {
	p, err := m.tagFilePath(region, bucket)
	if err != nil {
		return nil, err
	}
	tagsMu.Lock()
	defer tagsMu.Unlock()
	b, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var f bucketTagsFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	return cloneTags(f.Tags), nil
}

func (m *Manager) saveBucketTags(region, bucket string, tags []Tag) error {
	p, err := m.tagFilePath(region, bucket)
	if err != nil {
		return err
	}
	tagsMu.Lock()
	defer tagsMu.Unlock()
	if len(tags) == 0 {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
		return err
	}
	b, err := json.MarshalIndent(bucketTagsFile{Tags: cloneTags(tags)}, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func cloneTags(in []Tag) []Tag {
	if len(in) == 0 {
		return nil
	}
	out := make([]Tag, len(in))
	copy(out, in)
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

func mergeTags(existing, add []Tag) []Tag {
	byKey := make(map[string]string, len(existing)+len(add))
	for _, t := range existing {
		if t.Key == "" {
			continue
		}
		byKey[t.Key] = t.Value
	}
	for _, t := range add {
		if t.Key == "" {
			continue
		}
		byKey[t.Key] = t.Value
	}
	out := make([]Tag, 0, len(byKey))
	for k, v := range byKey {
		out = append(out, Tag{Key: k, Value: v})
	}
	return cloneTags(out)
}

func removeTagKeys(existing []Tag, keys []string) []Tag {
	drop := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		drop[k] = struct{}{}
	}
	out := make([]Tag, 0, len(existing))
	for _, t := range existing {
		if _, ok := drop[t.Key]; ok {
			continue
		}
		out = append(out, t)
	}
	return cloneTags(out)
}

func parseAmzTaggingHeader(h string) []Tag {
	h = strings.TrimSpace(h)
	if h == "" {
		return nil
	}
	vals, err := url.ParseQuery(h)
	if err != nil {
		return nil
	}
	var tags []Tag
	for k, vs := range vals {
		if k == "" || len(vs) == 0 {
			continue
		}
		tags = append(tags, Tag{Key: k, Value: vs[0]})
	}
	return cloneTags(tags)
}
