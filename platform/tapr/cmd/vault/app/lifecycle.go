package app

import (
	"context"
	"encoding/json"
	"time"

	"bytetrade.io/web3os/tapr/pkg/constants"
	"bytetrade.io/web3os/tapr/pkg/vault/infisical"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/klog/v2"
)

type ownerStore interface {
	EnsureOwner(context.Context, string, string, string) error
	StartRemoval(context.Context, string, bool) (infisical.Removal, error)
	FinishRemoval(context.Context, string, string) error
	ListOwners(context.Context) ([]infisical.VaultOwner, error)
	MarkOwner(context.Context, string, string, bool) error
	UnmarkOwner(context.Context, string, string) error
	PurgeHistory(context.Context, string, string) (int64, error)
	PurgeWorkspace(context.Context, string) error
}

type lifecycle struct {
	verifier
	owners ownerStore
	drop   func(context.Context, string, string) error
}
type userEvent struct {
	UID   string `json:"uid"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

func parseEvent(c *fiber.Ctx) (userEvent, error) {
	var e userEvent
	if json.Unmarshal(c.Body(), &e) != nil || len(validation.IsDNS1123Label(e.Name)) > 0 || e.Email == "" {
		return e, denied
	}
	id, err := uuid.Parse(e.UID)
	if err != nil || id == uuid.Nil || id.String() != e.UID {
		return e, denied
	}
	return e, nil
}

func acknowledged(c *fiber.Ctx) error { return c.JSON(fiber.Map{"code": 0}) }

func (l lifecycle) create(c *fiber.Ctx) error {
	e, err := parseEvent(c)
	if err != nil {
		return reject(c, err)
	}
	ctx, cancel := context.WithTimeout(c.UserContext(), 12*time.Second)
	defer cancel()
	u, err := l.user(ctx, e.Name)
	if err != nil {
		return reject(c, err)
	}
	if u.DeletionTimestamp != nil || string(u.UID) != e.UID || u.Name != e.Name || u.Spec.Email != e.Email {
		return reject(c, denied)
	}
	err = l.owners.EnsureOwner(ctx, e.UID, e.Name, e.Email)
	if err != nil {
		return reject(c, err)
	}
	return acknowledged(c)
}

type eventKey struct{}

func (l lifecycle) remove(issue fiber.Handler) fiber.Handler {
	return func(c *fiber.Ctx) error {
		e, err := parseEvent(c)
		if err != nil {
			return reject(c, err)
		}
		ctx, cancel := context.WithTimeout(c.UserContext(), 15*time.Second)
		defer cancel()
		c.SetUserContext(ctx)
		if _, err = l.gone(ctx, e.UID, e.Name); err != nil {
			return reject(c, err)
		}
		// Without a deletion event the account must have been marked first.
		r, err := l.owners.StartRemoval(ctx, e.UID, c.Get("l5d-client-id") == integrationPeer)
		if err != nil {
			return reject(c, err)
		}
		if r.Done {
			return acknowledged(c)
		}
		c.Locals(eventKey{}, e)
		c.Locals(infisical.RemovalKey{}, &r)
		c.Context().SetUserValueBytes(constants.UserEmailCtxKey, r.Email)
		return issue(c)
	}
}

func (l lifecycle) finish(c *fiber.Ctx) error {
	r := c.Locals(infisical.RemovalKey{}).(*infisical.Removal)
	e := c.Locals(eventKey{}).(userEvent)
	token, ok := c.Context().UserValueBytes(constants.UserAuthTokenCtxKey).(string)
	if !ok || token == "" {
		return reject(c, denied)
	}
	for _, id := range r.Workspaces {
		if err := l.owners.PurgeWorkspace(c.UserContext(), id); err != nil {
			return reject(c, err)
		}
		if err := l.drop(c.UserContext(), token, id); err != nil {
			return reject(c, err)
		}
	}
	if err := l.owners.FinishRemoval(c.UserContext(), e.UID, r.Account); err != nil {
		return reject(c, err)
	}
	klog.Infof("vault account removed user=%s uid=%s workspaces=%d", e.Name, e.UID, len(r.Workspaces))
	return acknowledged(c)
}
