package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"bytetrade.io/web3os/tapr/pkg/app/middleware"
	"bytetrade.io/web3os/tapr/pkg/kubesphere"
	"bytetrade.io/web3os/tapr/pkg/vault/infisical"
	"github.com/gofiber/fiber/v2"
	auth "k8s.io/api/authentication/v1"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
)

const (
	vaultAudience   = "settings-secrets.os-protected"
	peerSuffix      = ".serviceaccount.identity.os-mesh.cluster.local"
	integrationPeer = "integration.os-protected" + peerSuffix
	eventPeer       = "tapr-sysevent.os-framework" + peerSuffix
)

var denied = errors.New("unverified vault caller")

// The JSON field order is the wire contract of access.Instance.Digest.
type binding struct {
	Namespace, NamespaceType, Application, Account, Owner  string
	NamespaceUID, InstallationUID, WorkloadUID, AccountUID types.UID
}

func (b binding) digest() string {
	raw, _ := json.Marshal(b)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

type verifier struct {
	kube    kubernetes.Interface
	objects dynamic.Interface
	user    func(context.Context, string) (*kubesphere.User, error)
}

func field(obj *unstructured.Unstructured, path ...string) string {
	s, _, _ := unstructured.NestedString(obj.Object, path...)
	return s
}

func (v verifier) published(ctx context.Context, b binding, policy, capability string) error {
	fetch := func(resource, name string) (*unstructured.Unstructured, error) {
		obj, err := v.objects.Resource(schema.GroupVersionResource{Group: "access.olares.io", Version: "v1alpha2", Resource: resource}).Namespace("os-app-access").Get(ctx, name, meta.GetOptions{})
		if err != nil {
			return nil, err
		}
		if obj.GetDeletionTimestamp() != nil || obj.GetUID() == "" || field(obj, "status", "publication", "uid") != string(obj.GetUID()) {
			return nil, denied
		}
		return obj, nil
	}
	set, err := fetch("appcapabilitysets", "settings-secrets")
	if err != nil {
		return err
	}
	p, err := fetch("appaccesspolicies", policy)
	if err != nil {
		return err
	}
	if field(set, "spec", "target", "namespace") != "os-protected" || field(set, "spec", "target", "service") != "infisical-service" ||
		field(set, "spec", "target", "serviceAccount") != "infisical-sa" || field(set, "spec", "target", "portName") != "sidecar" ||
		field(p, "spec", "desiredState") != "Active" || field(p, "spec", "system", "targetRef") != set.GetName() ||
		field(p, "status", "publication", "targetUID") != string(set.GetUID()) ||
		field(p, "spec", "system", "source", "serviceAccount") != b.Account ||
		field(p, "spec", "system", "source", "application") != b.Application ||
		field(p, "spec", "system", "source", "namespaceType") != b.NamespaceType {
		return denied
	}
	caps, _, _ := unstructured.NestedStringSlice(p.Object, "spec", "system", "capabilities")
	allowed := false
	for _, c := range caps {
		if c == capability {
			allowed = true
		}
	}
	gen, _, _ := unstructured.NestedInt64(p.Object, "status", "observedGeneration")
	ids, _, _ := unstructured.NestedStringMap(p.Object, "status", "identities")
	count, _, _ := unstructured.NestedInt64(p.Object, "status", "matchedInstances")
	targetGen, found, err := unstructured.NestedInt64(p.Object, "status", "observedTargetGeneration")
	if !allowed || err != nil || !found || targetGen <= 0 || targetGen != set.GetGeneration() ||
		gen <= 0 || gen != p.GetGeneration() ||
		field(p, "status", "phase") != "Applied" || count != int64(len(ids)) || ids[b.Namespace] != b.digest() {
		return denied
	}
	if b.NamespaceType == "Platform" && (field(p, "spec", "system", "source", "namespace") != b.Namespace || field(p, "status", "publication", "sourceDigest") != ids[b.Namespace]) {
		return denied
	}
	return nil
}

func single(values []string) string {
	if len(values) != 1 {
		return ""
	}
	return values[0]
}

// Mesh names alone survive same-name recreation. Require a second, pod-bound
// proof and walk the live controller chain before comparing the publication.
func (v verifier) resolve(ctx context.Context, peer, bearer, capability string) (*kubesphere.User, error) {
	b := binding{Account: "system-frontend", NamespaceType: "UserSpace", Application: "olares-app"}
	workload, policy := "olares-app-deployment", "desktop-secret-workspace"
	if peer == eventPeer {
		if capability != "user-create" && capability != "user-delete" {
			return nil, denied
		}
		b = binding{Namespace: "os-framework", NamespaceType: "Platform", Application: "tapr-sysevent", Account: "tapr-sysevent", Owner: "platform"}
		workload, policy = b.Application, "sysevent-secret-users"
	} else {
		if capability == "user-create" || capability == "user-delete" {
			return nil, denied
		}
		b.Owner = strings.TrimSuffix(strings.TrimPrefix(peer, "system-frontend.user-space-"), peerSuffix)
		b.Namespace = "user-space-" + b.Owner
		if len(validation.IsDNS1123Label(b.Owner)) != 0 || peer != b.Account+"."+b.Namespace+peerSuffix {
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
		principal.Username != "system:serviceaccount:"+b.Namespace+":"+b.Account || principal.UID == "" || podName == "" || podUID == "" {
		return nil, denied
	}
	b.AccountUID = types.UID(principal.UID)
	opt := meta.GetOptions{}
	ns, err := v.kube.CoreV1().Namespaces().Get(ctx, b.Namespace, opt)
	if err != nil {
		return nil, err
	}
	if ns.UID == "" || ns.DeletionTimestamp != nil || ns.Status.Phase != v1.NamespaceActive {
		return nil, denied
	}
	b.NamespaceUID = ns.UID
	pod, err := v.kube.CoreV1().Pods(b.Namespace).Get(ctx, podName, opt)
	if err != nil {
		return nil, err
	}
	rsRef := meta.GetControllerOf(pod)
	if string(pod.UID) != podUID || pod.DeletionTimestamp != nil || pod.Spec.ServiceAccountName != b.Account || pod.Spec.HostNetwork ||
		rsRef == nil || rsRef.Kind != "ReplicaSet" || rsRef.UID == "" {
		return nil, denied
	}
	rs, err := v.kube.AppsV1().ReplicaSets(b.Namespace).Get(ctx, rsRef.Name, opt)
	if err != nil {
		return nil, err
	}
	ref := meta.GetControllerOf(rs)
	if rs.UID != rsRef.UID || rs.DeletionTimestamp != nil || ref == nil || ref.Kind != "Deployment" || ref.Name != workload || ref.UID == "" {
		return nil, denied
	}
	d, err := v.kube.AppsV1().Deployments(b.Namespace).Get(ctx, workload, opt)
	if err != nil {
		return nil, err
	}
	if d.UID != ref.UID || d.DeletionTimestamp != nil || d.Spec.Template.Spec.ServiceAccountName != b.Account || d.Spec.Template.Annotations["linkerd.io/inject"] != "enabled" {
		return nil, denied
	}
	b.WorkloadUID, b.InstallationUID = d.UID, d.UID
	var user *kubesphere.User
	if peer != eventPeer {
		app, err := v.objects.Resource(schema.GroupVersionResource{Group: "app.bytetrade.io", Version: "v1alpha1", Resource: "applications"}).Get(ctx, b.Namespace+"-"+b.Application, opt)
		if err != nil {
			return nil, err
		}
		system, _, _ := unstructured.NestedBool(app.Object, "spec", "isSysApp")
		if !system || app.GetUID() == "" || app.GetDeletionTimestamp() != nil || field(app, "spec", "deployment") != workload || field(app, "spec", "owner") != b.Owner || field(app, "spec", "namespace") != b.Namespace || field(app, "spec", "name") != b.Application ||
			app.GetAnnotations()["access.olares.io/account-uid"] != principal.UID || app.GetAnnotations()["access.olares.io/workload-uid"] != string(d.UID) {
			return nil, denied
		}
		b.InstallationUID = app.GetUID()
		user, err = v.user(ctx, b.Owner)
		if err != nil {
			return nil, err
		}
		if user.DeletionTimestamp != nil || user.UID == "" || user.Name != b.Owner || user.Spec.Email == "" ||
			ns.Labels["access.olares.io/tenant-uid"] != string(user.UID) || ns.Labels["bytetrade.io/ns-owner"] != b.Owner || ns.Labels["bytetrade.io/ns-type"] != "user-space" {
			return nil, denied
		}
	}
	return user, v.published(ctx, b, policy, capability)
}

func reject(c *fiber.Ctx, err error) error {
	status := fiber.StatusForbidden
	if err != denied && !errors.Is(err, infisical.ErrOwnership) && !apierrors.IsNotFound(err) && !apierrors.IsForbidden(err) {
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
		expected := path + "?workspace=settings"
		if event {
			expected = path
		}
		if c.OriginalURL() != expected || c.Method() != "POST" {
			return reject(c, denied)
		}
		for _, name := range []string{"Cookie", "Remote-User", "X-Authorization", "X-Caller-User", "X-HTTP-Method-Override", "X-Original-URL", "X-Olares-Caller-Jwt"} {
			if len(h.PeekAll(name)) != 0 {
				return reject(c, denied)
			}
		}
		if len(h.PeekAll("Content-Encoding")) != 0 || (!event && !validWorkspaceBody(c.BodyRaw(), capability)) {
			return reject(c, denied)
		}
		if peer == integrationPeer {
			if (capability != "list" && capability != "retrieve") || len(h.PeekAll("X-Bfl-User")) != 1 || len(validation.IsDNS1123Label(c.Get("X-Bfl-User"))) != 0 || len(h.PeekAll("Authorization")) != 0 {
				return reject(c, denied)
			}
			u, err := v.user(ctx, c.Get("X-Bfl-User"))
			if err != nil {
				return reject(c, err)
			}
			if u.DeletionTimestamp != nil || u.UID == "" || u.Name != c.Get("X-Bfl-User") || u.Spec.Email == "" {
				return reject(c, denied)
			}
			return middleware.WithVaultUser(c, u, next)
		}
		if len(h.PeekAll("X-Bfl-User")) != 0 || len(h.PeekAll("Authorization")) != 1 {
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

// Use a closed schema. The workspace and tenant never come from the body.
func validWorkspaceBody(body []byte, op string) bool {
	var args map[string]string
	if json.Unmarshal(body, &args) != nil || args == nil {
		return false
	}
	for key := range args {
		switch key {
		case "env":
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
	if op == "list" {
		return true
	}
	if args["name"] == "" {
		return false
	}
	_, hasValue := args["value"]
	return hasValue == (op == "create" || op == "update")
}
