package terminus

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"k8s.io/apimachinery/pkg/util/wait"
	"os"
	"path/filepath"
	"strings"
	"time"

	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/utils/ptr"
)

// Do not turn a missing Secret into a database password reset. Only an empty
// installation can bootstrap. Storage and API errors are not evidence of absence.
func emptyDatabase(ctx context.Context, k kubernetes.Interface, root string) error {
	if !filepath.IsAbs(root) {
		return errors.New("absolute data root required")
	}
	path := filepath.Join(root, "userdata", "dbdata", "pg_data")
	if st, err := os.Lstat(path); err == nil {
		if !st.IsDir() {
			return errors.New("unexpected Citus data path")
		}
		entries, err := os.ReadDir(path)
		if err != nil || len(entries) > 0 {
			return errors.New("existing Citus data requires the original credentials")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	opts := meta.GetOptions{}
	_, err := k.CoreV1().PersistentVolumes().Get(ctx, "citus-data-pv", opts)
	if !apierrors.IsNotFound(err) {
		return fmt.Errorf("cannot confirm absence of Citus storage")
	}
	_, err = k.CoreV1().PersistentVolumeClaims(platform).Get(ctx, "citus-data-pvc", opts)
	if !apierrors.IsNotFound(err) {
		return fmt.Errorf("cannot confirm absence of Citus claim")
	}
	_, err = k.AppsV1().StatefulSets(platform).Get(ctx, "citus", opts)
	if !apierrors.IsNotFound(err) {
		return fmt.Errorf("cannot confirm absence of Citus state")
	}
	return nil
}

func PrepareCitus(ctx context.Context, k kubernetes.Interface, root string, install types.UID, fresh bool) (types.UID, error) {
	const name = "pgcluster-admin"
	if install == "" {
		return "", errors.New("missing installation identity")
	}
	api := k.CoreV1().Secrets(platform)
	s, err := api.Get(ctx, name, meta.GetOptions{})
	if fresh && apierrors.IsNotFound(err) {
		if err := emptyDatabase(ctx, k, root); err != nil {
			return "", err
		}
		var raw [16]byte
		if _, err = rand.Read(raw[:]); err != nil {
			return "", err
		}
		_, writeErr := api.Create(ctx, &core.Secret{ObjectMeta: meta.ObjectMeta{Name: name, Namespace: platform, Annotations: map[string]string{installation: string(install)}}, Type: core.SecretTypeOpaque, Data: map[string][]byte{"user": []byte("olares"), "password": []byte(hex.EncodeToString(raw[:]))}}, meta.CreateOptions{})
		// Re-read even after an ambiguous write. Never attempt a second create here.
		s, err = api.Get(ctx, name, meta.GetOptions{})
		if err != nil && writeErr != nil {
			return "", errors.New("Citus credential creation was not confirmed")
		}
	}
	if err != nil {
		return "", fmt.Errorf("Citus credentials unavailable: %w", err)
	}
	pin := s.Annotations[installation]
	if s.DeletionTimestamp != nil || s.UID == "" || s.Type != core.SecretTypeOpaque || string(s.Data["user"]) != "olares" || len(s.Data["password"]) == 0 || (fresh || pin != "") && pin != string(install) {
		return "", errors.New("foreign or incomplete Citus credential")
	}
	return s.UID, nil
}

// Files owns the contents. Create the empty record once, then only validate it.
func PrepareMedia(ctx context.Context, k kubernetes.Interface) error {
	const name = "media-server-config"
	api := k.CoreV1().ConfigMaps("os-framework")
	cm, err := api.Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		cm, err = api.Create(ctx, &core.ConfigMap{ObjectMeta: meta.ObjectMeta{Name: name, Namespace: "os-framework"}}, meta.CreateOptions{})
		if apierrors.IsAlreadyExists(err) {
			cm, err = api.Get(ctx, name, meta.GetOptions{})
		}
	}
	if err != nil {
		return err
	}
	if cm.DeletionTimestamp != nil || ptr.Deref(cm.Immutable, false) {
		return errors.New("Files media configuration unavailable")
	}
	for _, key := range []string{"encoding", "system"} {
		data, ok := cm.Data[key]
		if _, conflict := cm.BinaryData[key]; conflict || ok && (!strings.HasPrefix(strings.TrimSpace(data), "{") || !json.Valid([]byte(data))) {
			return fmt.Errorf("invalid Files %s configuration", key)
		}
	}
	return nil
}

func (r *Rollout) PreparePlatform(ctx context.Context, k kubernetes.Interface, root string, fresh bool, values map[string]any) error {
	id, err := PrepareCitus(ctx, k, root, r.uid, fresh)
	if err != nil {
		return err
	}
	r.Platform(values)
	values["citusAdminUID"] = string(id)
	return nil
}
func (r *Rollout) WaitMiddleware(ctx context.Context, k kubernetes.Interface) error {
	return wait.PollUntilContextTimeout(ctx, 2*time.Second, 5*time.Minute, true, func(ctx context.Context) (bool, error) {
		sts, e := k.AppsV1().StatefulSets(platform).Get(ctx, "citus", meta.GetOptions{})
		if e != nil {
			return false, ignoreMissing(e)
		}
		op, e := k.AppsV1().Deployments(platform).Get(ctx, "tapr-middleware", meta.GetOptions{})
		if e != nil {
			return false, ignoreMissing(e)
		}
		return sts.DeletionTimestamp == nil && sts.Status.ObservedGeneration == sts.Generation && sts.Status.ReadyReplicas > 0 && op.DeletionTimestamp == nil && op.Spec.Template.Spec.ServiceAccountName == "middleware-operator" && op.Status.ObservedGeneration == op.Generation && op.Status.AvailableReplicas > 0, nil
	})
}
