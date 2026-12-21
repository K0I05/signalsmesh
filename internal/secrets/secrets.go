// Package secrets seals workspace secrets and expands ${secret:NAME}
// references in webhook URLs, headers and integration settings.
package secrets

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/K0I05/signalsmesh/internal/auth"
	"github.com/K0I05/signalsmesh/internal/store"
)

// NameRe is the allowed form of a secret name.
var NameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,62}$`)

var refRe = regexp.MustCompile(`\$\{secret:([A-Za-z][A-Za-z0-9_.-]{0,62})\}`)

// Vault reads and writes sealed secrets.
type Vault struct {
	DB     *store.Store
	Sealer *auth.Sealer
}

func aad(ws, name string) string { return "secret:" + ws + ":" + name }

// Put seals and stores a secret in ws.
func (v *Vault) Put(ctx context.Context, ws, name, value string) error {
	sealed, err := v.Sealer.Seal(value, aad(ws, name))
	if err != nil {
		return err
	}
	return v.DB.PutSecret(ctx, ws, name, sealed)
}

// Get returns the value of the nearest secret called name, looking in ws
// and then its ancestors.
func (v *Vault) Get(ctx context.Context, ws, name string) (string, error) {
	chain, err := v.DB.Ancestors(ctx, ws)
	if err != nil {
		return "", err
	}
	sealed, holder, err := v.DB.FindSecret(ctx, chain, name)
	if errors.Is(err, store.ErrNotFound) {
		return "", fmt.Errorf("secret %q not found", name)
	} else if err != nil {
		return "", err
	}
	return v.Sealer.Open(sealed, aad(holder, name))
}

// HasRefs reports whether s names any secret.
func HasRefs(s string) bool { return refRe.MatchString(s) }

// Expand replaces every ${secret:NAME} in s with the secret's value.
func (v *Vault) Expand(ctx context.Context, ws, s string) (string, error) {
	if v == nil || !HasRefs(s) {
		return s, nil
	}
	var firstErr error
	out := refRe.ReplaceAllStringFunc(s, func(m string) string {
		val, err := v.Get(ctx, ws, refRe.FindStringSubmatch(m)[1])
		if err != nil && firstErr == nil {
			firstErr = err
		}
		return val
	})
	return out, firstErr
}
