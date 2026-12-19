package app

import (
	"context"
	"encoding/json"
	"time"

	"bytetrade.io/web3os/tapr/pkg/constants"
	"bytetrade.io/web3os/tapr/pkg/kubesphere"
	"bytetrade.io/web3os/tapr/pkg/vault/infisical"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/validation"
)

type ownerStore interface {
	EnsureOwner(context.Context, string, string, string, time.Time) error
	StartRemoval(context.Context, string, string, string) (infisical.Removal, error)
	FinishRemoval(context.Context, string, string) error
}

type lifecycle struct {
	lookup func(context.Context, string) (*kubesphere.User, error)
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
	u, err := l.lookup(ctx, e.Name)
	if err != nil {
		return reject(c, err)
	}
	if u.DeletionTimestamp != nil || string(u.UID) != e.UID || u.Name != e.Name || u.Spec.Email != e.Email {
		return reject(c, denied)
	}
	err = l.owners.EnsureOwner(ctx, e.UID, e.Name, e.Email, u.CreationTimestamp.Time)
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
		// Only an actual NotFound confirms deletion. A live replacement, API
		// outage or denied lookup must never select an account for destruction.
		if _, err = l.lookup(ctx, e.Name); !apierrors.IsNotFound(err) {
			if err == nil {
				err = denied
			}
			return reject(c, err)
		}
		r, err := l.owners.StartRemoval(ctx, e.UID, e.Name, e.Email)
		if err != nil {
			return reject(c, err)
		}
		if r.Done {
			return acknowledged(c)
		}
		c.Locals(eventKey{}, e)
		c.Locals(infisical.RemovalKey{}, &r)
		c.Context().SetUserValueBytes(constants.UserEmailCtxKey, e.Email)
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
		if err := l.drop(c.UserContext(), token, id); err != nil {
			return reject(c, err)
		}
	}
	if err := l.owners.FinishRemoval(c.UserContext(), e.UID, r.Account); err != nil {
		return reject(c, err)
	}
	return acknowledged(c)
}
