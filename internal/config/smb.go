package config

import (
	"errors"
	"fmt"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/mailsvb/go-fs/internal/vfs"
)

// DefaultSMBShare is the name of the share there is when none is configured.
const DefaultSMBShare = "files"

// maxSMBShareName is the longest name of a share, in characters.
const maxSMBShareName = 80

// OfferedShares are the shares the server offers: the configured ones, or the
// whole served folder when there is none.
func (s SMB) OfferedShares() []SMBShare {
	if len(s.Shares) == 0 {
		return []SMBShare{{Name: DefaultSMBShare, Folder: "/"}}
	}
	return s.Shares
}

func (s SMB) validate() error {
	if err := checkPort("smb.port", s.Port); err != nil {
		return err
	}
	if err := checkAddress("smb.address", s.Address); err != nil {
		return err
	}
	if s.MaxConnections < 1 {
		return errors.New("smb.maxConnections has to be at least 1")
	}
	// a label of DNS, which Bonjour announces the name as, holds 63 bytes
	if len(s.Name) > 63 || strings.ContainsFunc(s.Name, func(r rune) bool { return r < ' ' }) {
		return fmt.Errorf("smb.name %q has to be at most 63 bytes, without control characters", s.Name)
	}
	return nil
}

// validateShares checks the shares. That the folder of one exists is not
// checked: a client may delete it, and that must not keep the file from
// loading. The server leaves such a share out and says so.
func (s SMB) validateShares() error {
	names := map[string]bool{}
	for i, share := range s.Shares {
		where := fmt.Sprintf("smb.shares[%d]", i)
		if err := checkShareName(share.Name); err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
		if names[strings.ToLower(share.Name)] {
			return fmt.Errorf("%s: %q is configured twice", where, share.Name)
		}
		names[strings.ToLower(share.Name)] = true
		if !strings.HasPrefix(share.Folder, "/") || strings.Contains(share.Folder, `\`) ||
			path.Clean(share.Folder) != share.Folder {
			return fmt.Errorf("%s %q: folder %q has to be a path in the served folder, "+
				"such as / or /music", where, share.Name, share.Folder)
		}
		first, _, _ := strings.Cut(share.Folder[1:], "/")
		if strings.EqualFold(first, vfs.ReservedName) {
			return fmt.Errorf("%s %q: folder %q is one go-fs keeps for itself", where, share.Name, share.Folder)
		}
		// an account that is not configured (any more) is left alone, so
		// removing one does not make the file fail to load
		for k, user := range share.AllowedUsers {
			if user == "" || strings.TrimSpace(user) != user {
				return fmt.Errorf("%s %q: allowedUsers[%d] %q is empty, or begins or ends with a space",
					where, share.Name, k, user)
			}
		}
	}
	return nil
}

// checkShareName reports a name a client could not connect to: one with a
// character that means something in a path, or one Windows keeps for itself.
func checkShareName(name string) error {
	switch {
	case name == "":
		return errors.New("a share has no name")
	case strings.TrimSpace(name) != name:
		return fmt.Errorf("the share name %q cannot begin or end with a space", name)
	case utf8.RuneCountInString(name) > maxSMBShareName:
		return fmt.Errorf("the share name %q is longer than %d characters", name, maxSMBShareName)
	case strings.HasSuffix(name, "$"):
		return fmt.Errorf("the share name %q cannot end with $, which marks a hidden share", name)
	case name == "." || name == "..":
		return fmt.Errorf("%q cannot be the name of a share", name)
	case strings.ContainsFunc(name, func(r rune) bool { return r < ' ' || strings.ContainsRune(`"/\[]:|<>+=;,*?%`, r) }):
		return fmt.Errorf("the share name %q holds a character a share name cannot have", name)
	}
	return nil
}

// checkSMBUser checks what SMB needs of an account. seen holds the accounts
// checked before it, by their name in lower case: SMB ignores case in a name,
// so two that differ in nothing else would be one.
func checkSMBUser(where string, user User, seen map[string]string) error {
	if user.Password == "" {
		return fmt.Errorf("%s %q has no password, which smb needs", where, user.Username)
	}
	if strings.Contains(user.Username, `\`) {
		return fmt.Errorf("%s %q sets smb, and an SMB username cannot hold a backslash", where, user.Username)
	}
	folded := strings.ToLower(user.Username)
	if other, taken := seen[folded]; taken {
		return fmt.Errorf("%s: %q and %q both set smb, which does not tell upper from lower case",
			where, other, user.Username)
	}
	seen[folded] = user.Username
	if user.Basefolder != "" {
		if err := checkShareName(user.Username); err != nil {
			return fmt.Errorf("%s %q sets smb and basefolder, which makes a share of its name: %w",
				where, user.Username, err)
		}
	}
	return nil
}
