package iam

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/wewantthefunk/twister-aws/internal/credentials"
)

const (
	accountID   = "000000000000"
	defaultUser = "default"
	defaultPath = "/"
	maxKeysUser = 2
)

var userNamePattern = regexp.MustCompile(`^[\w+=,.@-]+$`)

type iamFile struct {
	Users []userRecord `json:"users"`
	Keys  []keyRecord  `json:"keys"`
}

type userRecord struct {
	Name       string            `json:"name"`
	Path       string            `json:"path"`
	UserID     string            `json:"userId"`
	CreateDate time.Time         `json:"createDate"`
	Tags       map[string]string `json:"tags,omitempty"`
}

type keyRecord struct {
	UserName    string    `json:"userName"`
	AccessKeyID string    `json:"accessKeyId"`
	Status      string    `json:"status"`
	CreateDate  time.Time `json:"createDate"`
}

type store struct {
	mu    sync.Mutex
	path  string
	users map[string]*userRecord
	keys  map[string]*keyRecord
}

func newStore(path string) *store {
	return &store{
		path:  path,
		users: make(map[string]*userRecord),
		keys:  make(map[string]*keyRecord),
	}
}

func (st *store) load(provider *credentials.Provider) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.users = make(map[string]*userRecord)
	st.keys = make(map[string]*keyRecord)
	if st.path != "" {
		b, err := os.ReadFile(st.path)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err == nil && len(b) > 0 {
			var f iamFile
			if err := json.Unmarshal(b, &f); err != nil {
				return err
			}
			for i := range f.Users {
				u := f.Users[i]
				if u.Tags == nil {
					u.Tags = map[string]string{}
				}
				cp := u
				st.users[u.Name] = &cp
			}
			for i := range f.Keys {
				k := f.Keys[i]
				cp := k
				st.keys[k.AccessKeyID] = &cp
			}
		}
	}
	st.ensureDefaultLocked()
	st.syncProviderKeysLocked(provider)
	st.applyDisabledLocked(provider)
	return st.persistLocked()
}

func (st *store) persistLocked() error {
	if st.path == "" {
		return nil
	}
	f := iamFile{}
	for _, u := range st.users {
		f.Users = append(f.Users, *u)
	}
	sort.Slice(f.Users, func(i, j int) bool { return f.Users[i].Name < f.Users[j].Name })
	for _, k := range st.keys {
		f.Keys = append(f.Keys, *k)
	}
	sort.Slice(f.Keys, func(i, j int) bool { return f.Keys[i].AccessKeyID < f.Keys[j].AccessKeyID })
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(st.path), 0o750); err != nil {
		return err
	}
	tmp := st.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, st.path)
}

func (st *store) ensureDefaultLocked() {
	if _, ok := st.users[defaultUser]; ok {
		return
	}
	st.users[defaultUser] = newUser(defaultUser, defaultPath, nil)
}

func (st *store) syncProviderKeysLocked(provider *credentials.Provider) {
	if provider == nil {
		return
	}
	for _, ak := range provider.AccessKeyIDs() {
		if _, ok := st.keys[ak]; ok {
			continue
		}
		st.keys[ak] = &keyRecord{
			UserName:    defaultUser,
			AccessKeyID: ak,
			Status:      "Active",
			CreateDate:  time.Now().UTC(),
		}
	}
	for id, k := range st.keys {
		if provider.Allowlist()[id] == "" {
			delete(st.keys, id)
			continue
		}
		if _, ok := st.users[k.UserName]; !ok {
			k.UserName = defaultUser
		}
	}
}

func (st *store) applyDisabledLocked(provider *credentials.Provider) {
	if provider == nil {
		return
	}
	for id, k := range st.keys {
		provider.SetAccessKeyDisabled(id, k.Status != "Active")
	}
}

func newUser(name, path string, tags map[string]string) *userRecord {
	if path == "" {
		path = defaultPath
	}
	if tags == nil {
		tags = map[string]string{}
	}
	return &userRecord{
		Name:       name,
		Path:       path,
		UserID:     newUserID(),
		CreateDate: time.Now().UTC(),
		Tags:       tags,
	}
}

func newUserID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "AIDA" + strings.ToUpper(hex.EncodeToString([]byte(fmt.Sprintf("%d", time.Now().UnixNano()))))[:16]
	}
	return "AIDA" + strings.ToUpper(hex.EncodeToString(b[:]))
}

func userARN(u *userRecord) string {
	p := strings.Trim(u.Path, "/")
	if p == "" {
		return "arn:aws:iam::" + accountID + ":user/" + u.Name
	}
	return "arn:aws:iam::" + accountID + ":user/" + p + "/" + u.Name
}

func validUserName(name string) bool {
	return name != "" && len(name) <= 64 && userNamePattern.MatchString(name)
}

func validPath(path string) bool {
	if path == "/" {
		return true
	}
	return strings.HasPrefix(path, "/") && strings.HasSuffix(path, "/") && len(path) <= 512
}

func validPathPrefix(prefix string) bool {
	if prefix == "" || len(prefix) > 512 || prefix[0] != '/' {
		return false
	}
	for i := 1; i < len(prefix); i++ {
		c := prefix[i]
		if c < 0x21 || c > 0x7f {
			return false
		}
	}
	return true
}

var (
	errNoSuchEntity        = errors.New("NoSuchEntity")
	errEntityAlreadyExists = errors.New("EntityAlreadyExists")
	errDeleteConflict      = errors.New("DeleteConflict")
	errLimitExceeded       = errors.New("LimitExceeded")
	errInvalidInput        = errors.New("InvalidInput")
)

func (st *store) createUser(name, path string, tags map[string]string) (*userRecord, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if !validUserName(name) {
		return nil, errInvalidInput
	}
	if path == "" {
		path = defaultPath
	}
	if !validPath(path) {
		return nil, errInvalidInput
	}
	if _, ok := st.users[name]; ok {
		return nil, errEntityAlreadyExists
	}
	u := newUser(name, path, tags)
	st.users[name] = u
	if err := st.persistLocked(); err != nil {
		delete(st.users, name)
		return nil, err
	}
	cp := *u
	return &cp, nil
}

func (st *store) listUsers() []userRecord {
	st.mu.Lock()
	defer st.mu.Unlock()
	out := make([]userRecord, 0, len(st.users))
	for _, u := range st.users {
		cp := *u
		cp.Tags = cloneTags(u.Tags)
		out = append(out, cp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (st *store) getUser(name string) (*userRecord, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	u, ok := st.users[name]
	if !ok {
		return nil, errNoSuchEntity
	}
	cp := *u
	cp.Tags = cloneTags(u.Tags)
	return &cp, nil
}

func (st *store) updateUser(name, newName, newPath string) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	u, ok := st.users[name]
	if !ok {
		return errNoSuchEntity
	}
	if newName == "" {
		newName = name
	}
	if !validUserName(newName) {
		return errInvalidInput
	}
	if newPath == "" {
		newPath = u.Path
	}
	if !validPath(newPath) {
		return errInvalidInput
	}
	if newName != name {
		if _, exists := st.users[newName]; exists {
			return errEntityAlreadyExists
		}
		delete(st.users, name)
		u.Name = newName
		st.users[newName] = u
		for _, k := range st.keys {
			if k.UserName == name {
				k.UserName = newName
			}
		}
	}
	u.Path = newPath
	return st.persistLocked()
}

func (st *store) deleteUser(name string) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, ok := st.users[name]; !ok {
		return errNoSuchEntity
	}
	for _, k := range st.keys {
		if k.UserName == name {
			return errDeleteConflict
		}
	}
	delete(st.users, name)
	return st.persistLocked()
}

func (st *store) listUserKeys(userName string) ([]keyRecord, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, ok := st.users[userName]; !ok {
		return nil, errNoSuchEntity
	}
	var out []keyRecord
	for _, k := range st.keys {
		if k.UserName == userName {
			out = append(out, *k)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AccessKeyID < out[j].AccessKeyID })
	return out, nil
}

func (st *store) addKey(userName, accessKeyID string) (*keyRecord, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, ok := st.users[userName]; !ok {
		return nil, errNoSuchEntity
	}
	n := 0
	for _, k := range st.keys {
		if k.UserName == userName {
			n++
		}
	}
	if n >= maxKeysUser {
		return nil, errLimitExceeded
	}
	k := &keyRecord{
		UserName:    userName,
		AccessKeyID: accessKeyID,
		Status:      "Active",
		CreateDate:  time.Now().UTC(),
	}
	st.keys[accessKeyID] = k
	if err := st.persistLocked(); err != nil {
		delete(st.keys, accessKeyID)
		return nil, err
	}
	cp := *k
	return &cp, nil
}

func (st *store) getKey(accessKeyID string) (*keyRecord, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	k, ok := st.keys[accessKeyID]
	if !ok {
		return nil, errNoSuchEntity
	}
	cp := *k
	return &cp, nil
}

func (st *store) updateKeyStatus(userName, accessKeyID, status string) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	k, ok := st.keys[accessKeyID]
	if !ok {
		return errNoSuchEntity
	}
	if userName != "" && k.UserName != userName {
		return errNoSuchEntity
	}
	if status != "Active" && status != "Inactive" {
		return errInvalidInput
	}
	k.Status = status
	return st.persistLocked()
}

func (st *store) deleteKey(userName, accessKeyID string) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	k, ok := st.keys[accessKeyID]
	if !ok {
		return errNoSuchEntity
	}
	if userName != "" && k.UserName != userName {
		return errNoSuchEntity
	}
	delete(st.keys, accessKeyID)
	return st.persistLocked()
}

func (st *store) userForKey(accessKeyID string) string {
	st.mu.Lock()
	defer st.mu.Unlock()
	if k, ok := st.keys[accessKeyID]; ok {
		return k.UserName
	}
	return defaultUser
}

func (st *store) tagUser(name string, tags map[string]string) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	u, ok := st.users[name]
	if !ok {
		return errNoSuchEntity
	}
	if u.Tags == nil {
		u.Tags = map[string]string{}
	}
	for k, v := range tags {
		u.Tags[k] = v
	}
	return st.persistLocked()
}

func (st *store) untagUser(name string, keys []string) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	u, ok := st.users[name]
	if !ok {
		return errNoSuchEntity
	}
	for _, k := range keys {
		delete(u.Tags, k)
	}
	return st.persistLocked()
}

func cloneTags(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
