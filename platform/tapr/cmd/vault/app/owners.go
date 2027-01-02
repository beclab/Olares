package app

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"bytetrade.io/web3os/tapr/pkg/kubesphere"
	"bytetrade.io/web3os/tapr/pkg/vault/infisical"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/klog/v2"
)

// The cluster's answer cannot be trusted right now. Callers must retry later
// and must not read this as "the user is gone".
var errUncertain = errors.New("user state is uncertain")

// gone succeeds only with proof that the User behind uid no longer exists.
// replaced is true when another User now has the same name.
func (v verifier) gone(ctx context.Context, uid, name string) (replaced bool, err error) {
	u, err := v.user(ctx, name)
	if err == nil {
		if u == nil || u.UID == "" {
			return false, errUncertain
		}
		if string(u.UID) == uid {
			return false, denied
		}
		// The owner cannot be deleted, so a new UID means the cluster was rebuilt.
		if u.Annotations[kubesphere.UserAnnotationOwnerRole] == "owner" {
			return false, errUncertain
		}
		return true, nil
	}
	if !apierrors.IsNotFound(err) {
		return false, errUncertain
	}
	// A missing CRD answers NotFound as well. The owner must still be listed.
	users, err := v.users(ctx)
	if err != nil {
		return false, errUncertain
	}
	owner := false
	for _, u := range users {
		if string(u.UID) == uid {
			return false, denied
		}
		owner = owner || u.Annotations[kubesphere.UserAnnotationOwnerRole] == "owner"
	}
	if !owner {
		return false, errUncertain
	}
	return false, nil
}

type ownerRequest struct {
	UID       string `json:"uid"`
	Name      string `json:"name"`
	Workspace string `json:"workspace"`
}

func parseOwner(c *fiber.Ctx) (ownerRequest, error) {
	var r ownerRequest
	if json.Unmarshal(c.Body(), &r) != nil || len(validation.IsDNS1123Label(r.Name)) > 0 {
		return r, denied
	}
	if id, err := uuid.Parse(r.UID); err != nil || id == uuid.Nil || id.String() != r.UID {
		return r, denied
	}
	return r, nil
}

func (l lifecycle) list(c *fiber.Ctx) error {
	ctx, cancel := context.WithTimeout(c.UserContext(), 10*time.Second)
	defer cancel()
	owners, err := l.owners.ListOwners(ctx)
	if err != nil {
		return reject(c, err)
	}
	return c.JSON(fiber.Map{"code": 0, "data": owners})
}

func (l lifecycle) mark(c *fiber.Ctx) error {
	r, err := parseOwner(c)
	if err != nil {
		return reject(c, err)
	}
	ctx, cancel := context.WithTimeout(c.UserContext(), 12*time.Second)
	defer cancel()
	replaced, err := l.gone(ctx, r.UID, r.Name)
	if err != nil {
		klog.Warningf("vault account not marked user=%s uid=%s: %v", r.Name, r.UID, err)
		return reject(c, err)
	}
	if err := l.owners.MarkOwner(ctx, r.UID, r.Name, replaced); err != nil {
		return reject(c, err)
	}
	klog.Infof("vault account marked user=%s uid=%s replaced=%t", r.Name, r.UID, replaced)
	return acknowledged(c)
}

func (l lifecycle) unmark(c *fiber.Ctx) error {
	r, err := parseOwner(c)
	if err != nil {
		return reject(c, err)
	}
	ctx, cancel := context.WithTimeout(c.UserContext(), 12*time.Second)
	defer cancel()
	u, err := l.user(ctx, r.Name)
	if err != nil {
		return reject(c, err)
	}
	if u == nil || string(u.UID) != r.UID || u.DeletionTimestamp != nil {
		return reject(c, denied)
	}
	if err := l.owners.UnmarkOwner(ctx, r.UID, r.Name); err != nil {
		return reject(c, err)
	}
	klog.Infof("vault account unmarked user=%s uid=%s", r.Name, r.UID)
	return acknowledged(c)
}

func (l lifecycle) purge(c *fiber.Ctx) error {
	r, err := parseOwner(c)
	if err != nil || (r.Workspace != settingsWorkspace && r.Workspace != infisical.IntegrationWorkspace) {
		return reject(c, denied)
	}
	ctx, cancel := context.WithTimeout(c.UserContext(), 60*time.Second)
	defer cancel()
	n, err := l.owners.PurgeHistory(ctx, r.UID, r.Workspace)
	if err != nil {
		return reject(c, err)
	}
	return c.JSON(fiber.Map{"code": 0, "data": fiber.Map{"versions": n}})
}
