package images

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/beclab/Olares/framework/app-service/pkg/utils/registry"

	appv1alpha1 "github.com/beclab/api/api/app.bytetrade.io/v1alpha1"
	containerd "github.com/containerd/containerd/v2/client"
	"github.com/containerd/containerd/v2/core/images"
	"github.com/containerd/errdefs"
	"github.com/containerd/platforms"
	refdocker "github.com/distribution/reference"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/klog/v2"
)

const maxRetries = 6

var (
	sock = "/var/run/containerd/containerd.sock"
)

type PullOptions struct {
	AppName      string
	OwnerName    string
	AppNamespace string
}

type ImageService interface {
	PullImage(ctx context.Context, ref string, opts PullOptions) (string, error)
	Progress(ctx context.Context, ref string, opts PullOptions) (string, error)
}

type imageService struct {
	client *containerd.Client
}

func NewClient(ctx context.Context) (*imageService, context.Context, context.CancelFunc, error) {
	var cancel context.CancelFunc
	ctx, cancel = context.WithCancel(ctx)
	_, err := os.Stat(sock)
	if err != nil {
		return nil, ctx, cancel, err
	}
	client, err := containerd.New(sock, containerd.WithDefaultNamespace("k8s.io"),
		containerd.WithTimeout(10*time.Second))
	if err != nil {
		return nil, ctx, cancel, err
	}
	return &imageService{
		client: client,
	}, ctx, cancel, nil
}

func (is *imageService) PullImage(ctx context.Context, ref appv1alpha1.Ref, opts PullOptions) (string, error) {
	originNamed, err := refdocker.ParseDockerRef(ref.Name)
	if err != nil {
		return ref.Name, err
	}
	ref.Name = originNamed.String()
	// Resolve the original registry through containerd's hosts configuration.
	replacedRef := originNamed.String()

	ongoing := newJobs(replacedRef, originNamed.String())

	imageName, err := is.GetExistsImage(originNamed.String())
	if err != nil && !errors.Is(err, errdefs.ErrNotFound) {
		klog.Infof("Failed to get image status err=%v", err)
		return "", err
	}
	present := imageName != ""

	pctx, stopProgress := context.WithCancel(ctx)

	progress := make(chan struct{})

	rCtx := &containerd.RemoteContext{
		Resolver:        registry.NewResolver(ctx),
		PlatformMatcher: platforms.Default(),
	}
	remoteOpts := []containerd.RemoteOpt{
		containerd.WithResolver(rCtx.Resolver),
		containerd.WithPlatformMatcher(rCtx.PlatformMatcher),
		containerd.WithImageHandler(images.HandlerFunc(func(_ context.Context, desc ocispec.Descriptor) ([]ocispec.Descriptor, error) {
			ongoing.add(desc)
			return nil, nil
		})),
		containerd.WithPullUnpack,
	}

	go func() {
		showProgress(pctx, rCtx, ongoing, is.client.ContentStore(), shouldPUllImage(ref, present), opts)
		close(progress)
	}()

	if shouldPUllImage(ref, present) {
		downloadFunc := func() error {
			attempt := 1

			for {
				_, err = is.client.Pull(pctx, replacedRef, remoteOpts...)
				if err == nil {
					break
				}

				select {
				case <-pctx.Done():
					return pctx.Err()
				default:
				}

				if attempt >= maxRetries {
					return fmt.Errorf("download failed after %d attempts: %v", attempt, err)
				}

				delay := attempt * 5
				ticker := time.NewTicker(time.Second)
				klog.Infof("attempt %d", attempt)
				attempt++
			selectLoop:
				for {
					klog.Infof("Retrying in %d seconds", delay)
					select {
					case <-ticker.C:
						delay--
						if delay == 0 {
							ticker.Stop()
							break selectLoop
						}
					case <-pctx.Done():
						ticker.Stop()
						return pctx.Err()
					}
				}
			}
			err = is.tag(pctx, replacedRef, originNamed.String())
			if err != nil {
				return err
			}
			return nil
		}

		err = downloadFunc()
	}

	stopProgress()
	if err != nil {
		klog.Infof("fetch image name=%s err=%v", ref, err)
		return "", err
	}

	// Even on success, do not block forever on showProgress: it can be stuck
	// in retries (e.g. resolving manifest from a content store that has not
	// yet been populated). If the parent context is canceled we must return
	// promptly so the caller's wg.Wait()/reconcile can unwind.
	select {
	case <-progress:
	case <-ctx.Done():
		klog.Infof("fetch image name=%s pull ok but ctx canceled before progress drained err=%v", ref, ctx.Err())
		return "", ctx.Err()
	}
	return originNamed.String(), nil
}

func (is *imageService) Progress(ctx context.Context, ref string, opts PullOptions) (string, error) {
	return "", nil
}

func (is *imageService) GetExistsImage(ref string) (string, error) {
	name, err := refdocker.ParseDockerRef(ref)
	if err != nil {
		return "", err
	}
	image, err := is.client.GetImage(context.TODO(), name.String())
	if err != nil {
		return "", err
	}
	return image.Name(), nil
}

func (is *imageService) tag(ctx context.Context, ref, targetRef string) error {
	if ref == targetRef {
		return nil
	}
	ctx, done, err := is.client.WithLease(ctx)
	if err != nil {
		return err
	}
	defer done(ctx)
	imgService := is.client.ImageService()
	image, err := imgService.Get(ctx, ref)
	if err != nil {
		return err
	}
	image.Name = targetRef
	if _, err = imgService.Create(ctx, image); err != nil {
		if errdefs.IsAlreadyExists(err) {
			if err = imgService.Delete(ctx, targetRef); err != nil {
				return err
			}
			if _, err = imgService.Create(ctx, image); err != nil {
				return err
			}
		} else {
			return err
		}
	}
	return nil
}

func shouldPUllImage(ref appv1alpha1.Ref, imagePresent bool) bool {
	if ref.ImagePullPolicy == corev1.PullNever {
		return false
	}
	if ref.ImagePullPolicy == corev1.PullAlways ||
		(ref.ImagePullPolicy == corev1.PullIfNotPresent && (!imagePresent)) {
		return true
	}
	return false
}
