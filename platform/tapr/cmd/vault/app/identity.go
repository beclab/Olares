package app

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"bytetrade.io/web3os/tapr/pkg/app/middleware"
	"bytetrade.io/web3os/tapr/pkg/kubesphere"
	"bytetrade.io/web3os/tapr/pkg/vault/infisical"
	"bytetrade.io/web3os/tapr/pkg/vault/infisical/controllers"
	"github.com/gofiber/fiber/v2"
	auth "k8s.io/api/authentication/v1"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"
)

const (
	vaultAudience   = "settings-secrets.os-protected"
	peerSuffix      = ".serviceaccount.identity.os-mesh.cluster.local"
	integrationPeer = "integration.os-protected" + peerSuffix
	eventPeer       = "tapr-sysevent.os-framework" + peerSuffix

	settingsWorkspace = "settings"

	ownersList   = "owners-list"
	ownerMark    = "owner-mark"
	ownerUnmark  = "owner-unmark"
	historyPurge = "history-purge"
)

var denied = errors.New("unverified vault caller")

// recordName is the closed set of names the credential service may use in its
// own workspace. Names never carry a domain or an account.
var recordName = regexp.MustCompile(`^[a-z][a-z0-9_-]{2,79}$`)

type verifier struct {
	kube    kubernetes.Interface
	objects dynamic.Interface
	user    func(context.Context, string) (*kubesphere.User, error)
	users   func(context.Context) ([]*kubesphere.User, error)
}

func field(obj *unstructured.Unstructured, path ...string) string {
	s, _, _ := unstructured.NestedString(obj.Object, path...)
	return s
}

func single(values []string) string {
	if len(values) != 1 {
		return ""
	}
	return values[0]
}

// Linkerd authorizes the operation. Match the pod-bound token to the peer
// before deriving any user context or accepting a lifecycle event.
func (v verifier) resolve(ctx context.Context, peer, bearer, capability string) (*kubesphere.User, error) {
	account, namespace, workload := "tapr-sysevent", "os-framework", "tapr-sysevent"
	event := capability == "user-create" || capability == "user-delete"
	if event != (peer == eventPeer) {
		return nil, denied
	}
	var owner string
	if !event {
		owner = strings.TrimSuffix(strings.TrimPrefix(peer, "system-frontend.user-space-"), peerSuffix)
		account, namespace, workload = "system-frontend", "user-space-"+owner, "olares-app-deployment"
		if len(validation.IsDNS1123Label(namespace)) != 0 || len(validation.IsDNS1123Label(owner)) != 0 || peer != account+"."+namespace+peerSuffix {
			return nil, denied
		}
	}
	token, ok := strings.CutPrefix(bearer, "Bearer ")
	if !ok || token == "" || strings.ContainsAny(token, " ,\t\r\n") {
		return nil, denied
	}
	review, err := v.kube.AuthenticationV1().TokenReviews().Create(ctx, &auth.TokenReview{Spec: auth.TokenReviewSpec{Token: token, Audiences: []string{vaultAudience}}}, meta.CreateOptions{})
	if err != nil {
		return nil, err
	}
	principal := review.Status.User
	podName := single(principal.Extra["authentication.kubernetes.io/pod-name"])
	podUID := single(principal.Extra["authentication.kubernetes.io/pod-uid"])
	if !review.Status.Authenticated || review.Status.Error != "" || single(review.Status.Audiences) != vaultAudience ||
		principal.Username != "system:serviceaccount:"+namespace+":"+account || principal.UID == "" || podName == "" || podUID == "" {
		return nil, denied
	}
	opt := meta.GetOptions{}
	ns, err := v.kube.CoreV1().Namespaces().Get(ctx, namespace, opt)
	if err != nil {
		return nil, err
	}
	if ns.UID == "" || ns.DeletionTimestamp != nil || ns.Status.Phase != v1.NamespaceActive {
		return nil, denied
	}
	pod, err := v.kube.CoreV1().Pods(namespace).Get(ctx, podName, opt)
	if err != nil {
		return nil, err
	}
	rsRef := meta.GetControllerOf(pod)
	if string(pod.UID) != podUID || pod.DeletionTimestamp != nil || pod.Spec.ServiceAccountName != account || pod.Spec.HostNetwork ||
		rsRef == nil || rsRef.APIVersion != "apps/v1" || rsRef.Kind != "ReplicaSet" || rsRef.UID == "" {
		return nil, denied
	}
	rs, err := v.kube.AppsV1().ReplicaSets(namespace).Get(ctx, rsRef.Name, opt)
	if err != nil {
		return nil, err
	}
	ref := meta.GetControllerOf(rs)
	if rs.UID != rsRef.UID || rs.DeletionTimestamp != nil || ref == nil || ref.APIVersion != "apps/v1" || ref.Kind != "Deployment" || ref.Name != workload || ref.UID == "" {
		return nil, denied
	}
	d, err := v.kube.AppsV1().Deployments(namespace).Get(ctx, workload, opt)
	if err != nil {
		return nil, err
	}
	if d.UID != ref.UID || d.DeletionTimestamp != nil || d.Spec.Template.Spec.HostNetwork || d.Spec.Template.Spec.ServiceAccountName != account || d.Spec.Template.Annotations["linkerd.io/inject"] != "enabled" {
		return nil, denied
	}
	if event {
		return nil, nil
	}
	app, err := v.objects.Resource(schema.GroupVersionResource{Group: "app.bytetrade.io", Version: "v1alpha1", Resource: "applications"}).Get(ctx, namespace+"-olares-app", opt)
	if err != nil {
		return nil, err
	}
	system, _, _ := unstructured.NestedBool(app.Object, "spec", "isSysApp")
	if !system || app.GetUID() == "" || app.GetDeletionTimestamp() != nil ||
		field(app, "spec", "deployment") != workload || field(app, "spec", "owner") != owner ||
		field(app, "spec", "namespace") != namespace || field(app, "spec", "name") != "olares-app" ||
		app.GetAnnotations()["access.olares.io/account-uid"] != principal.UID ||
		app.GetAnnotations()["access.olares.io/workload-uid"] != string(d.UID) {
		return nil, denied
	}
	return v.tenant(ctx, owner, ns)
}

func (v verifier) tenant(ctx context.Context, owner string, ns *v1.Namespace) (*kubesphere.User, error) {
	if ns.Name != "user-space-"+owner || ns.UID == "" || ns.DeletionTimestamp != nil || ns.Status.Phase != v1.NamespaceActive ||
		ns.Labels["bytetrade.io/ns-owner"] != owner || ns.Labels["bytetrade.io/ns-type"] != "user-space" {
		return nil, denied
	}
	user, err := v.user(ctx, owner)
	if err != nil {
		return nil, err
	}
	if user == nil || user.DeletionTimestamp != nil || user.UID == "" || user.Name != owner || user.Spec.Email == "" {
		return nil, denied
	}
	// The release records the pair in the protected enrollment namespace.
	// A namespace label cannot establish the identity of a recreated User.
	pin, err := v.kube.CoreV1().ConfigMaps("os-app-access").Get(ctx, "entry-"+ns.Name, meta.GetOptions{})
	if err != nil {
		return nil, err
	}
	if pin.UID == "" || pin.DeletionTimestamp != nil || pin.Annotations["access.olares.io/namespace-uid"] != string(ns.UID) || pin.Annotations["access.olares.io/owner-uid"] != string(user.UID) {
		return nil, denied
	}
	return user, nil
}

func reject(c *fiber.Ctx, err error) error {
	status := fiber.StatusForbidden
	if !errors.Is(err, denied) && !errors.Is(err, infisical.ErrOwnership) && !apierrors.IsNotFound(err) && !apierrors.IsForbidden(err) {
		status = fiber.StatusServiceUnavailable
	}
	return c.Status(status).JSON(fiber.Map{"code": status, "message": "vault identity unavailable"})
}

func (v verifier) guard(path, capability string, next fiber.Handler) fiber.Handler {
	return func(c *fiber.Ctx) error {
		h := &c.Request().Header
		ctx, cancel := context.WithTimeout(c.UserContext(), 2*time.Second)
		defer cancel()
		if len(h.PeekAll("l5d-client-id")) != 1 {
			return reject(c, denied)
		}
		peer := c.Get("l5d-client-id")
		event := capability == "user-create" || capability == "user-delete"
		maintenance := capability == ownersList || capability == ownerMark || capability == ownerUnmark || capability == historyPurge
		if maintenance && peer != integrationPeer {
			return reject(c, denied)
		}
		workspace, matched := settingsWorkspace, c.OriginalURL() == path+"?workspace="+settingsWorkspace
		switch {
		case event || maintenance:
			workspace, matched = "", c.OriginalURL() == path
		case peer == integrationPeer && c.OriginalURL() == path+"?workspace="+infisical.IntegrationWorkspace:
			workspace, matched = infisical.IntegrationWorkspace, true
		}
		if !matched || c.Method() != "POST" {
			return reject(c, denied)
		}
		for _, name := range []string{"Cookie", "Remote-User", "X-Authorization", "X-Caller-User", "X-HTTP-Method-Override", "X-Original-URL", "X-Olares-Caller-Jwt"} {
			if len(h.PeekAll(name)) != 0 {
				return reject(c, denied)
			}
		}
		if len(h.PeekAll("Content-Encoding")) != 0 {
			return reject(c, denied)
		}
		if peer == integrationPeer && (maintenance || capability == "user-delete") {
			if len(h.PeekAll("X-Bfl-User")) != 0 || len(h.PeekAll("Authorization")) != 0 {
				return reject(c, denied)
			}
			return next(c)
		}
		if peer == integrationPeer {
			// Integration authenticates the upstream operation. Constrain its
			// delegation to a live tenant and the credential types it consumes.
			owner, legacy, ok := integrationOwner(h.PeekAll("X-Bfl-User"), c.BodyRaw())
			if !ok || len(validation.IsDNS1123Label(owner)) != 0 ||
				len(validation.IsDNS1123Label("user-space-"+owner)) != 0 || len(h.PeekAll("Authorization")) != 0 ||
				!validWorkspaceBody(c.BodyRaw(), capability, owner, workspace) {
				return reject(c, denied)
			}
			if legacy {
				klog.Warning("legacy_owner_header vault credential read")
			}
			ns, err := v.kube.CoreV1().Namespaces().Get(ctx, "user-space-"+owner, meta.GetOptions{})
			if err != nil {
				return reject(c, err)
			}
			u, err := v.tenant(ctx, owner, ns)
			if err != nil {
				return reject(c, err)
			}
			if workspace == settingsWorkspace {
				c.Locals(infisical.LegacyOnlyKey{}, true)
			}
			return middleware.WithVaultUser(c, u, next)
		}
		if len(h.PeekAll("X-Bfl-User")) != 0 || len(h.PeekAll("Authorization")) != 1 ||
			(!event && !validWorkspaceBody(c.BodyRaw(), capability, "", workspace)) {
			return reject(c, denied)
		}
		user, err := v.resolve(ctx, peer, c.Get("Authorization"), capability)
		if err != nil {
			return reject(c, err)
		}
		h.Del("Authorization")
		if event {
			return next(c)
		}
		return middleware.WithVaultUser(c, user, next)
	}
}

// integrationOwner reads the tenant of an integration credential call.
// A user header is the legacy form. The new form names the tenant in the body
// and must not also carry a user header.
func integrationOwner(users [][]byte, body []byte) (string, bool, bool) {
	var args map[string]string
	if json.Unmarshal(body, &args) != nil || args == nil {
		return "", false, false
	}
	switch len(users) {
	case 1:
		if args["tenant"] != "" {
			return "", false, false
		}
		return string(users[0]), true, true
	case 0:
		if args["tenant"] == "" {
			return "", false, false
		}
		return args["tenant"], false, true
	default:
		return "", false, false
	}
}

// Use a closed schema. Only integration may name the tenant in the body.
func validWorkspaceBody(body []byte, op, delegate, workspace string) bool {
	var args map[string]string
	if json.Unmarshal(body, &args) != nil || args == nil {
		return false
	}
	for key := range args {
		switch key {
		case "env":
		case "tenant":
			if delegate == "" || args["tenant"] != delegate {
				return false
			}
		case "include":
			if delegate == "" || op != "list" || args["include"] != controllers.IncludeUnreadable {
				return false
			}
		case "name":
			if op == "list" {
				return false
			}
		case "value":
			if op != "create" && op != "update" {
				return false
			}
		default:
			return false
		}
	}
	if delegate != "" {
		if args["env"] != "prod" {
			return false
		}
		key := args["name"]
		if workspace == infisical.IntegrationWorkspace {
			if op != "list" && !recordName.MatchString(key) {
				return false
			}
		} else {
			// Records written before 1.12.9 are only read and, once copied,
			// deleted. Other settings stay out of reach.
			backup, isBackup := strings.CutPrefix(key, "settings-backup-")
			switch op {
			case "list":
			case "retrieve":
				if !infisical.LegacyCredential(key) && (!isBackup || backup == "") {
					return false
				}
			case "delete":
				if !infisical.LegacyCredential(key) {
					return false
				}
			default:
				return false
			}
		}
	}
	if op == "list" {
		return true
	}
	if args["name"] == "" {
		return false
	}
	_, hasValue := args["value"]
	return hasValue == (op == "create" || op == "update")
}
