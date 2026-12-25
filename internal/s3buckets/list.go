package s3buckets

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ListedObject is one row for ListObjects / ListObjectsV2 Contents.
type ListedObject struct {
	Key          string
	LastModified time.Time
	Size         int64
	ETag         string
}

// ListedBucket is one bucket for ListBuckets, including the directory mtime.
type ListedBucket struct {
	Name         string
	Region       string
	CreationDate time.Time
}

// ListBucketsInRegion returns buckets in the signing region, optionally filtered
// by name prefix, sorted by name.
func (m *Manager) ListBucketsInRegion(region, prefix string) ([]ListedBucket, error) {
	if !IsValidRegionSegment(NormalizeRegion(region)) {
		return nil, ErrInvalidRegion
	}
	all, err := m.ListBuckets()
	if err != nil {
		return nil, err
	}
	want := NormalizeRegion(region)
	var out []ListedBucket
	for _, b := range all {
		if b.Region != want {
			continue
		}
		if prefix != "" && !strings.HasPrefix(b.Name, prefix) {
			continue
		}
		created := time.Time{}
		if fi, err := os.Stat(m.BucketPath(b.Region, b.Name)); err == nil {
			created = fi.ModTime().UTC()
		}
		out = append(out, ListedBucket{Name: b.Name, Region: b.Region, CreationDate: created})
	}
	return out, nil
}

// ListObjectsInput selects a page of keys in a bucket.
type ListObjectsInput struct {
	Prefix            string
	Delimiter         string
	Marker            string
	StartAfter        string
	ContinuationToken string
	MaxKeys           int
}

// ListObjectsOutput is one page of ListObjects / ListObjectsV2 results.
type ListObjectsOutput struct {
	Objects               []ListedObject
	CommonPrefixes        []string
	IsTruncated           bool
	NextContinuationToken string
	NextMarker            string
}

// ListObjectsV2 returns object metadata for all keys in the bucket with the given
// prefix, sorted by key, using continuation-token as a 0-based offset into that
// sorted list (same encoding as the NextContinuationToken we return). maxKeys
// is clamped to [1, 1000]. Nested keys are returned in full (no delimiter).
func (m *Manager) ListObjectsV2(region, bucket, prefix string, maxKeys int, continuationToken string) ([]ListedObject, bool, string, error) {
	out, err := m.ListObjects(region, bucket, ListObjectsInput{
		Prefix:            prefix,
		MaxKeys:           maxKeys,
		ContinuationToken: continuationToken,
	})
	if err != nil {
		return nil, false, "", err
	}
	return out.Objects, out.IsTruncated, out.NextContinuationToken, nil
}

// ListObjects returns one page of object keys, optionally grouped by delimiter.
// Continuation-token is a 0-based offset into the grouped listing. Marker and
// StartAfter skip entries whose key is less than or equal to that value.
func (m *Manager) ListObjects(region, bucket string, in ListObjectsInput) (ListObjectsOutput, error) {
	var zero ListObjectsOutput
	if !IsValidRegionSegment(NormalizeRegion(region)) {
		return zero, ErrInvalidRegion
	}
	if !IsValidBucketName(bucket) {
		return zero, ErrInvalidBucketName
	}
	if m == nil || m.Root == "" {
		return zero, errors.New("s3: empty root")
	}
	bp := m.BucketPath(region, bucket)
	if _, err := os.Stat(bp); err != nil {
		if os.IsNotExist(err) {
			return zero, ErrNoSuchBucket
		}
		return zero, err
	}
	maxKeys := in.MaxKeys
	if maxKeys < 1 {
		maxKeys = 1000
	}
	if maxKeys > 1000 {
		maxKeys = 1000
	}

	keys, err := collectObjectKeysUnderPrefix(bp, in.Prefix)
	if err != nil {
		return zero, err
	}
	sort.Strings(keys)
	entries := groupKeysByDelimiter(keys, in.Prefix, in.Delimiter)

	start := 0
	if in.ContinuationToken != "" {
		n, err := strconv.Atoi(in.ContinuationToken)
		if err != nil || n < 0 {
			return zero, ErrInvalidListContinuation
		}
		if n > len(entries) {
			n = len(entries)
		}
		start = n
	} else {
		after := in.StartAfter
		if after == "" {
			after = in.Marker
		}
		if after != "" {
			for start < len(entries) && entries[start].key <= after {
				start++
			}
		}
	}
	end := start + maxKeys
	if end > len(entries) {
		end = len(entries)
	}
	page := entries[start:end]
	out := ListObjectsOutput{
		IsTruncated: end < len(entries),
	}
	if out.IsTruncated {
		out.NextContinuationToken = strconv.Itoa(end)
		if len(page) > 0 {
			out.NextMarker = page[len(page)-1].key
		}
	}

	out.Objects = make([]ListedObject, 0, len(page))
	for _, e := range page {
		if e.prefix {
			out.CommonPrefixes = append(out.CommonPrefixes, e.key)
			continue
		}
		p, err := m.objectPath(region, bucket, e.key)
		if err != nil {
			return zero, err
		}
		fi, err := os.Stat(p)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return zero, err
		}
		if fi.IsDir() {
			continue
		}
		etag, err := fileMD5Hex(p)
		if err != nil {
			return zero, err
		}
		out.Objects = append(out.Objects, ListedObject{
			Key:          e.key,
			LastModified: fi.ModTime().UTC(),
			Size:         fi.Size(),
			ETag:         fmt.Sprintf("%q", etag),
		})
	}
	return out, nil
}

type listEntry struct {
	key    string
	prefix bool
}

func groupKeysByDelimiter(keys []string, prefix, delimiter string) []listEntry {
	if delimiter == "" {
		out := make([]listEntry, 0, len(keys))
		for _, key := range keys {
			out = append(out, listEntry{key: key})
		}
		return out
	}
	seen := make(map[string]struct{})
	var out []listEntry
	for _, key := range keys {
		rest := key
		if prefix != "" && strings.HasPrefix(key, prefix) {
			rest = key[len(prefix):]
		}
		if i := strings.Index(rest, delimiter); i >= 0 {
			cp := prefix + rest[:i+len(delimiter)]
			if _, ok := seen[cp]; ok {
				continue
			}
			seen[cp] = struct{}{}
			out = append(out, listEntry{key: cp, prefix: true})
			continue
		}
		out = append(out, listEntry{key: key})
	}
	return out
}

func collectObjectKeysUnderPrefix(bucketRoot, prefix string) ([]string, error) {
	var keys []string
	err := filepath.WalkDir(bucketRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(bucketRoot, path)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(rel)
		if prefix != "" && !strings.HasPrefix(key, prefix) {
			return nil
		}
		keys = append(keys, key)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return keys, nil
}

func fileMD5Hex(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := md5.New()
	if _, err := io.CopyBuffer(h, f, make([]byte, 32*1024)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// awsURLEncode percent-encodes s the way S3 encoding-type=url does: every byte
// except unreserved characters (A–Z, a–z, 0–9, hyphen, underscore, period, tilde).
func awsURLEncode(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_', c == '.', c == '~':
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			const hexdigits = "0123456789ABCDEF"
			b.WriteByte(hexdigits[c>>4])
			b.WriteByte(hexdigits[c&0x0f])
		}
	}
	return b.String()
}

func encodeListValue(s, encodingType string) string {
	if encodingType != "url" {
		return s
	}
	return awsURLEncode(s)
}
