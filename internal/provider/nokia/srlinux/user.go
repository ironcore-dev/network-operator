// SPDX-FileCopyrightText: SAP SE or an SAP affiliate company and IronCore contributors
// SPDX-License-Identifier: Apache-2.0

package srlinux

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/go-crypt/crypt/algorithm/shacrypt"

	"github.com/ironcore-dev/network-operator/internal/apistatus"
	"github.com/ironcore-dev/network-operator/internal/provider"
	"github.com/ironcore-dev/network-operator/internal/transport/gnmiext"
)

var _ provider.UserProvider = (*Provider)(nil)

func (p *Provider) EnsureUser(ctx context.Context, req *provider.EnsureUserRequest) error {
	if err := validateUser(req); err != nil {
		return err
	}

	u := &User{
		Username: req.Username,
		Role:     req.Roles,
	}
	if req.SSHKey != "" {
		u.SSHKey = []string{req.SSHKey}
	}

	current := &User{Username: req.Username}
	if err := p.client.GetConfig(ctx, current); err != nil && !errors.Is(err, gnmiext.ErrNil) {
		return fmt.Errorf("user: failed to get user %q: %w", req.Username, err)
	}

	// An empty password leaves the password on the device untouched. Sending the
	// stored value keeps the merge below a no-op when nothing changed.
	u.Password = current.Password
	if req.Password != "" {
		pwd, err := hashPassword(req.Password, current.Password)
		if err != nil {
			return fmt.Errorf("user: failed to encode password for user %q: %w", req.Username, err)
		}
		u.Password = pwd
	}

	// The user is merged so that settings made outside the operator are kept, and only
	// the roles and ssh-keys are made exact. A merge appends to leaf-lists, so a
	// differing leaf-list is deleted first: gNMI applies the deletes of a SetRequest
	// before its updates.
	sb := new(gnmiext.SetBuilder)
	if len(current.Role) > 0 && !slices.Equal(current.Role, u.Role) {
		sb.Delete(&UserLeafList{Username: req.Username, Name: userRoleLeaf})
	}
	if len(current.SSHKey) > 0 && !slices.Equal(current.SSHKey, u.SSHKey) {
		sb.Delete(&UserLeafList{Username: req.Username, Name: userSSHKeyLeaf})
	}
	sb.Patch(u)
	return p.client.Do(ctx, sb)
}

func (p *Provider) DeleteUser(ctx context.Context, req *provider.DeleteUserRequest) error {
	return p.client.Delete(ctx, &User{Username: req.Username})
}

// hashPassword returns stored if it is a SHA-crypt hash of password, so that an
// unchanged password sends no update. SR Linux stores a password given as a hash as
// is. Otherwise, e.g. for a changed password or a hash SR Linux created itself from
// cleartext, it returns a new SHA-512 crypt hash with a random salt.
func hashPassword(password, stored string) (string, error) {
	if d, err := shacrypt.Decode(stored); err == nil && d.Match(password) {
		return stored, nil
	}
	h, err := shacrypt.New(
		shacrypt.WithVariant(shacrypt.VariantSHA512),
		shacrypt.WithIterations(shacrypt.IterationsDefaultOmitted),
	)
	if err != nil {
		return "", err
	}
	d, err := h.Hash(password)
	if err != nil {
		return "", err
	}
	return d.Encode(), nil
}

// reservedUsernames are built-in SR Linux accounts that cannot be configured as users.
var reservedUsernames = []string{"admin", "linuxadmin", "root", "srlinux"}

const (
	maxUsernameLength = 32
	maxUserRoles      = 32
)

func validateUser(req *provider.EnsureUserRequest) error {
	var violations []apistatus.FieldViolation
	if slices.Contains(reservedUsernames, req.Username) {
		violations = append(violations, apistatus.FieldViolation{
			Field:       "spec.username",
			Description: fmt.Sprintf("username %q is reserved on Nokia SR Linux", req.Username),
		})
	}
	if len(req.Username) > maxUsernameLength {
		violations = append(violations, apistatus.FieldViolation{
			Field:       "spec.username",
			Description: fmt.Sprintf("username must be at most %d characters on Nokia SR Linux", maxUsernameLength),
		})
	}
	if len(req.Roles) > maxUserRoles {
		violations = append(violations, apistatus.FieldViolation{
			Field:       "spec.roles",
			Description: fmt.Sprintf("at most %d roles are supported on Nokia SR Linux", maxUserRoles),
		})
	}
	if len(violations) > 0 {
		return apistatus.NewInvalidArgumentError(violations...)
	}
	return nil
}

// Compile-time assertions.
var (
	_ gnmiext.DataElement = (*User)(nil)
	_ gnmiext.DataElement = (*UserLeafList)(nil)
)

const (
	userRoleLeaf   = "role"
	userSSHKeyLeaf = "ssh-key"
)

// User represents a single Nokia SRL local user, keyed by username. The roles must
// exist under system/aaa/authorization/role; the device rejects unknown roles.
type User struct {
	// Username is the list key and is used only for XPath construction.
	Username string `json:"-"`
	// Password is empty only for a user created without a password, so omitting it
	// matches the device state.
	Password string `json:"password,omitempty" sensitive:"true"`
	// Role is ordered-by user on SR Linux, so it is kept in API order.
	Role   []string `json:"role"`
	SSHKey []string `json:"ssh-key,omitempty"`
}

func (u *User) XPath() string {
	return fmt.Sprintf("system/aaa/authentication/user[username=%s]", u.Username)
}

// UserLeafList targets one leaf-list of a user for deletion.
type UserLeafList struct {
	Username string
	Name     string
}

func (l *UserLeafList) XPath() string {
	return fmt.Sprintf("system/aaa/authentication/user[username=%s]/%s", l.Username, l.Name)
}
