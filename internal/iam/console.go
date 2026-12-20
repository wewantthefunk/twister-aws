package iam

import (
	"errors"
	"time"
)

// ConsoleUser is IAM user metadata for the management console (no secrets).
type ConsoleUser struct {
	Name       string            `json:"name"`
	Path       string            `json:"path"`
	UserID     string            `json:"userId"`
	CreateDate time.Time         `json:"createDate"`
	Tags       map[string]string `json:"tags,omitempty"`
}

// ConsoleKey is access-key metadata for the management console. Secret material is never included.
type ConsoleKey struct {
	UserName    string    `json:"userName"`
	AccessKeyID string    `json:"accessKeyId"`
	Status      string    `json:"status"`
	CreateDate  time.Time `json:"createDate"`
}

func (s *Service) ensureStore() {
	if s.store == nil {
		s.store = newStore("")
		_ = s.store.load(s.Provider)
	}
}

// ConsoleUsers lists IAM users for the management console.
func (s *Service) ConsoleUsers() []ConsoleUser {
	if s == nil {
		return nil
	}
	s.ensureStore()
	users := s.store.listUsers()
	out := make([]ConsoleUser, 0, len(users))
	for _, u := range users {
		out = append(out, ConsoleUser{
			Name:       u.Name,
			Path:       u.Path,
			UserID:     u.UserID,
			CreateDate: u.CreateDate,
			Tags:       cloneTags(u.Tags),
		})
	}
	return out
}

// ConsoleKeys lists access keys for one user. Secrets are omitted.
func (s *Service) ConsoleKeys(userName string) ([]ConsoleKey, error) {
	if s == nil {
		return nil, errors.New("iam not configured")
	}
	s.ensureStore()
	keys, err := s.store.listUserKeys(userName)
	if err != nil {
		return nil, err
	}
	out := make([]ConsoleKey, 0, len(keys))
	for _, k := range keys {
		out = append(out, ConsoleKey{
			UserName:    k.UserName,
			AccessKeyID: k.AccessKeyID,
			Status:      k.Status,
			CreateDate:  k.CreateDate,
		})
	}
	return out, nil
}

// ConsoleCreateUser creates an IAM user with the default path.
func (s *Service) ConsoleCreateUser(name string) error {
	if s == nil {
		return errors.New("iam not configured")
	}
	s.ensureStore()
	_, err := s.store.createUser(name, defaultPath, nil)
	return err
}

// ConsoleDeleteUser deletes an IAM user that has no remaining access keys.
func (s *Service) ConsoleDeleteUser(name string) error {
	if s == nil {
		return errors.New("iam not configured")
	}
	s.ensureStore()
	return s.store.deleteUser(name)
}

// ConsoleCreateAccessKey creates a key pair for userName. The secret is returned once.
func (s *Service) ConsoleCreateAccessKey(userName string) (accessKeyID, secretAccessKey string, err error) {
	if s == nil || s.Provider == nil {
		return "", "", errors.New("iam not configured")
	}
	s.ensureStore()
	accessKeyID, secretAccessKey, err = newKeyPair()
	if err != nil {
		return "", "", err
	}
	if _, err := s.store.addKey(userName, accessKeyID); err != nil {
		return "", "", err
	}
	if err := s.Provider.AddAccessKeyAndPersist(accessKeyID, secretAccessKey); err != nil {
		_ = s.store.deleteKey(userName, accessKeyID)
		return "", "", err
	}
	return accessKeyID, secretAccessKey, nil
}

// ConsoleDeleteAccessKey removes a key from IAM metadata and the SigV4 allowlist.
func (s *Service) ConsoleDeleteAccessKey(userName, accessKeyID string) error {
	if s == nil || s.Provider == nil {
		return errors.New("iam not configured")
	}
	s.ensureStore()
	if err := s.store.deleteKey(userName, accessKeyID); err != nil {
		return err
	}
	return s.Provider.DeleteAccessKeyAndPersist(accessKeyID)
}

// ConsoleSetAccessKeyStatus sets Active or Inactive and updates SigV4 verification.
func (s *Service) ConsoleSetAccessKeyStatus(userName, accessKeyID, status string) error {
	if s == nil || s.Provider == nil {
		return errors.New("iam not configured")
	}
	s.ensureStore()
	if err := s.store.updateKeyStatus(userName, accessKeyID, status); err != nil {
		return err
	}
	s.Provider.SetAccessKeyDisabled(accessKeyID, status != "Active")
	return nil
}
