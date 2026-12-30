package controllers

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"time"

	natsevent "github.com/beclab/Olares/framework/app-service/pkg/event"
	"github.com/beclab/Olares/framework/app-service/pkg/mesh"
	"github.com/beclab/Olares/framework/app-service/pkg/security"
	traffic "github.com/beclab/Olares/framework/app-service/pkg/trafficpolicy/controller"
	"github.com/beclab/Olares/framework/app-service/pkg/users"
	"github.com/beclab/Olares/framework/app-service/pkg/users/activeusers"
	"github.com/beclab/Olares/framework/app-service/pkg/users/userspace/v1"
	"github.com/beclab/Olares/framework/app-service/pkg/utils"
	"github.com/beclab/Olares/framework/app-service/pkg/utils/sliceutil"

	iamv1alpha2 "github.com/beclab/api/iam/v1alpha2"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	utilwait "k8s.io/apimachinery/pkg/util/wait"
	applyCorev1 "k8s.io/client-go/applyconfigurations/core/v1"
	applyMetav1 "k8s.io/client-go/applyconfigurations/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	toolscache "k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/retry"
	"k8s.io/klog/v2"
	"k8s.io/utils/pointer"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"
)

var errUserDeletionSuperseded = errors.New("original deleting User no longer matches")

// UserController reconciles a User object.
type UserController struct {
	client.Client
	KubeConfig *rest.Config
	apiReader  client.Reader
	directory  interface {
		Create(context.Context, users.DirectoryCreateRequest) (users.DirectoryUser, error)
		Delete(context.Context, string, string) error
	}
}

// SetupWithManager sets up the controller with the Manager.
func (r *UserController) SetupWithManager(mgr ctrl.Manager) error {
	r.directory = users.NewDirectoryClient(r.KubeConfig)
	r.apiReader = mgr.GetAPIReader()
	c, err := controller.New("user-controller", mgr, controller.Options{
		MaxConcurrentReconciles: 1,
		Reconciler:              r,
	})
	if err != nil {
		klog.Errorf("user-controller setup failed %v", err)
		return fmt.Errorf("user-controller setup failed %w", err)
	}

	err = c.Watch(source.Kind(
		mgr.GetCache(),
		&iamv1alpha2.User{},
		handler.TypedEnqueueRequestsFromMapFunc(
			func(ctx context.Context, user *iamv1alpha2.User) []reconcile.Request {
				return []reconcile.Request{{NamespacedName: types.NamespacedName{
					Name: user.GetName(),
				}}}
			}),
		predicate.TypedFuncs[*iamv1alpha2.User]{
			CreateFunc: func(e event.TypedCreateEvent[*iamv1alpha2.User]) bool {
				obj := e.Object
				if obj.Status.State == "Failed" {
					return false
				}
				klog.Infof("create enque name: %s, state: %s", obj.Name, obj.Status.State)
				return true
			},
			UpdateFunc: func(e event.TypedUpdateEvent[*iamv1alpha2.User]) bool {
				oldObj := e.ObjectOld
				newObj := e.ObjectNew
				oldSpec := oldObj.Spec
				if newObj.Spec.InitialPassword == "" {
					oldSpec.InitialPassword = ""
				}
				return newObj.DeletionTimestamp != nil || !reflect.DeepEqual(oldSpec, newObj.Spec) ||
					oldObj.Annotations[users.UserAnnotationSyncToLldapKey] != newObj.Annotations[users.UserAnnotationSyncToLldapKey]
			},
			DeleteFunc: func(e event.TypedDeleteEvent[*iamv1alpha2.User]) bool {
				return true
			},
		},
	))

	if err != nil {
		klog.Errorf("user-controller add watch failed %v", err)
		return fmt.Errorf("add watch failed %w", err)
	}

	// Register a side-channel informer event handler that maintains the
	// process-local activated-users cache (pkg/users/activeusers). The
	// cache is consumed by the NATS event fan-out for v3 / shared apps
	// to avoid a kube API call on every published event.
	//
	// This handler is independent of the reconcile predicate above:
	//   • The reconcile predicate filters which events should enqueue
	//     a reconcile request (heavy work: LLDAP sync, app creation).
	//   • This handler fires for *every* informer event (Add / Update /
	//     Delete, including pure annotation changes such as
	//     wizard-status flipping to "completed") and only does a cheap
	//     in-memory map mutation. Decoupling them keeps annotation
	//     updates from triggering unnecessary user reconciles.
	//
	// controller-runtime guarantees "Events to a single handler are
	// delivered sequentially", so Add/Update/Delete on the same user
	// cannot race with each other for this handler. See the cache
	// package's locking notes for the cross-handler concurrency story.
	if err := r.registerActiveUsersHandler(mgr); err != nil {
		klog.Errorf("user-controller register active-users handler failed %v", err)
		return fmt.Errorf("register active-users handler failed %w", err)
	}

	return nil
}

func (r *UserController) registerActiveUsersHandler(mgr ctrl.Manager) error {
	informer, err := mgr.GetCache().GetInformer(context.Background(), &iamv1alpha2.User{})
	if err != nil {
		return fmt.Errorf("get user informer failed: %w", err)
	}
	_, err = informer.AddEventHandler(toolscache.ResourceEventHandlerFuncs{
		AddFunc: func(obj interface{}) {
			u, ok := obj.(*iamv1alpha2.User)
			if !ok {
				return
			}
			activeusers.Upsert(u)
		},
		UpdateFunc: func(_, newObj interface{}) {
			u, ok := newObj.(*iamv1alpha2.User)
			if !ok {
				return
			}
			activeusers.Upsert(u)
		},
		DeleteFunc: func(obj interface{}) {
			// Informers may deliver the deletion as the User itself or
			// as DeletedFinalStateUnknown (if the informer's watch was
			// reset and the actual delete event was missed). Handle
			// both shapes so a missed delete still evicts the cache.
			switch u := obj.(type) {
			case *iamv1alpha2.User:
				activeusers.Delete(u.GetName())
			case toolscache.DeletedFinalStateUnknown:
				if uu, ok := u.Obj.(*iamv1alpha2.User); ok {
					activeusers.Delete(uu.GetName())
				}
			}
		},
	})
	return err
}

func (r *UserController) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	klog.Infof("start reconcile user %s", req.Name)

	// Fetch the User instance
	user := &iamv1alpha2.User{}
	err := r.Get(ctx, req.NamespacedName, user)
	if err != nil {
		if apierrors.IsNotFound(err) {
			// User was deleted, handle cleanup if needed
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	if user.ObjectMeta.DeletionTimestamp.IsZero() {
		if !sliceutil.HasString(user.Finalizers, users.UserFinalizer) {
			user.ObjectMeta.Finalizers = append(user.ObjectMeta.Finalizers, users.UserFinalizer)
			if updateErr := r.Update(ctx, user); updateErr != nil {
				klog.Errorf("failed to update user %v", updateErr)
				return ctrl.Result{}, updateErr
			}
		}
	} else {
		if sliceutil.HasString(user.ObjectMeta.Finalizers, users.UserFinalizer) {
			if err := r.reconcileUserDeletion(ctx, user); err != nil {
				if errors.Is(err, errUserDeletionSuperseded) {
					klog.InfoS("Stopped cleanup for superseded User", "user", user.Name, "uid", user.UID,
						"directoryUUID", user.Annotations[users.DirectoryUUIDAnnotation])
					return ctrl.Result{}, nil
				}
				klog.ErrorS(err, "User cleanup will retry", "user", user.Name, "uid", user.UID,
					"directoryUUID", user.Annotations[users.DirectoryUUIDAnnotation])
				return ctrl.Result{}, err
			}
		}
		return ctrl.Result{}, nil
	}
	if err = r.syncDirectoryUser(ctx, user); err != nil {
		return ctrl.Result{}, err
	}

	if user.Status.State == "" || user.Status.State == "Creating" {
		ret, err := r.handleUserCreation(ctx, user)
		time.Sleep(time.Second)
		return ret, err
	}
	klog.Infof("finish reconcile user %s", req.Name)

	return ctrl.Result{}, nil
}

func (r *UserController) reconcileUserDeletion(ctx context.Context, user *iamv1alpha2.User) error {
	if _, err := r.readDeletingUser(ctx, user); err != nil {
		return err
	}
	if err := r.deleteDirectoryUser(ctx, user); err != nil {
		return err
	}
	if err := r.deleteRoleBindings(ctx, user); err != nil {
		return err
	}
	if err := r.handleUserDeletion(ctx, user); err != nil {
		return err
	}
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		latest, err := r.readDeletingUser(ctx, user)
		if err != nil {
			return err
		}
		latest.Finalizers = sliceutil.RemoveString(latest.Finalizers, func(item string) bool {
			return item == users.UserFinalizer
		})
		if err := r.Update(ctx, latest); err != nil {
			return err
		}
		klog.InfoS("App-service user resource cleanup completed", "user", user.Name, "uid", user.UID,
			"directoryUUID", user.Annotations[users.DirectoryUUIDAnnotation])
		r.publish("Delete", latest.Name, latest.Annotations[users.AnnotationUserDeleter])
		return nil
	})
}

func (r *UserController) readDeletingUser(ctx context.Context, original *iamv1alpha2.User) (*iamv1alpha2.User, error) {
	var current iamv1alpha2.User
	if err := r.apiReader.Get(ctx, client.ObjectKeyFromObject(original), &current); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, errUserDeletionSuperseded
		}
		return nil, err
	}
	if current.UID != original.UID || current.DeletionTimestamp.IsZero() ||
		!current.DeletionTimestamp.Equal(original.DeletionTimestamp) ||
		current.Annotations[users.DirectoryUUIDAnnotation] != original.Annotations[users.DirectoryUUIDAnnotation] ||
		!sliceutil.HasString(current.Finalizers, users.UserFinalizer) {
		return nil, errUserDeletionSuperseded
	}
	return &current, nil
}

func (r *UserController) deleteDirectoryUser(ctx context.Context, user *iamv1alpha2.User) error {
	if user.Annotations[users.UserAnnotationOwnerRole] == "owner" {
		return fmt.Errorf("owner %s cannot be deleted", user.Name)
	}
	uuid := user.Annotations[users.DirectoryUUIDAnnotation]
	if uuid == "" && user.Annotations[users.UserAnnotationSyncedToLldapKeyy] != "true" &&
		user.Annotations[users.UserAnnotationSyncToLldapKey] != "true" {
		return nil
	}
	if uuid == "" {
		return fmt.Errorf("user %s is missing the directory UUID required for deletion", user.Name)
	}
	if err := r.directory.Delete(ctx, user.Name, uuid); err != nil {
		return fmt.Errorf("delete directory user %s through Authelia: %w", user.Name, err)
	}
	return nil
}

func (r *UserController) deleteRoleBindings(ctx context.Context, user *iamv1alpha2.User) error {
	if len(user.Name) > validation.LabelValueMaxLength {
		// ignore invalid label value error
		return nil
	}

	clusterRoleBinding := &rbacv1.ClusterRoleBinding{}
	if _, err := r.readDeletingUser(ctx, user); err != nil {
		return err
	}
	err := r.Client.DeleteAllOf(ctx, clusterRoleBinding, client.MatchingLabels{iamv1alpha2.UserReferenceLabel: user.Name})
	if err != nil {
		klog.Errorf("failed to delete all of clusterrolebinding %v", err)
		return err
	}

	roleBindingList := &rbacv1.RoleBindingList{}
	err = r.Client.List(ctx, roleBindingList, client.MatchingLabels{iamv1alpha2.UserReferenceLabel: user.Name})
	if err != nil {
		klog.Errorf("failed to get rolebindinglist %v", err)
		return err
	}

	for _, roleBinding := range roleBindingList.Items {
		if _, err := r.readDeletingUser(ctx, user); err != nil {
			return err
		}
		if err := r.Client.Delete(ctx, &roleBinding, client.Preconditions{UID: &roleBinding.UID}); client.IgnoreNotFound(err) != nil {
			klog.Errorf("failed to delete rolebinding %v", err)
			return err
		}
	}
	return nil
}

func (r *UserController) handleUserCreation(ctx context.Context, user *iamv1alpha2.User) (ctrl.Result, error) {
	klog.Infof("starting user creation for %s", user.Name)

	// Update status to Creating
	if user.Status.State != "Creating" {
		err := r.updateUserStatus(ctx, user, "Creating", "Starting user creation process")
		if err != nil {
			klog.Errorf("failed to update user status to Created %v", err)
			return ctrl.Result{}, err
		}
	}

	// Check cluster pod capacity
	klog.Infof("start check cluster pod capacity.....")
	isSatisfied, err := r.checkClusterPodCapacity(ctx)
	if err != nil {
		message := fmt.Sprintf("failed to check cluster capacity %v", err)
		klog.Error(message)
		updateErr := r.updateUserStatus(ctx, user, "Failed", message)
		if updateErr != nil {
			klog.Errorf("failed to update user status to Created %v", updateErr)
		}
		return ctrl.Result{}, updateErr
	}
	if !isSatisfied {
		updateErr := r.updateUserStatus(ctx, user, "Failed", "Insufficient pods can allocate in the cluster")
		if updateErr != nil {
			klog.Errorf("failed to update user status to Failed %v", updateErr)
		}
		return ctrl.Result{}, updateErr
	}

	// Create user resources
	err = r.createUserResources(ctx, user)
	if errors.Is(err, traffic.ErrTenantPending) {
		return ctrl.Result{RequeueAfter: 2 * time.Second}, nil
	}
	if err != nil {
		klog.Errorf("failed to create user resource %v", err)
		updateErr := r.updateUserStatus(ctx, user, "Failed", fmt.Sprintf("Failed to create user resources: %v", err))
		if updateErr != nil {
			klog.Errorf("failed to update user status: %v", updateErr)
		}
		return ctrl.Result{}, updateErr
	}
	klog.Infof("create user resource success: %s", user.Name)
	updateErr := r.updateUserStatus(ctx, user, "Created", "Created user success")
	if updateErr != nil {
		klog.Errorf("failed to update user status to Created %v", updateErr)
	} else {
		klog.Infof("publish user creation event.....")
		r.publish("Create", user.Name, user.Annotations[users.AnnotationUserCreator])
	}
	return ctrl.Result{}, updateErr
}

func (r *UserController) publish(topic, user, operator string) {
	natsevent.PublishUserEventToQueue(topic, user, operator)
}

func (r *UserController) handleUserDeletion(ctx context.Context, user *iamv1alpha2.User) error {
	klog.Infof("starting user deletion for %s", user.Name)

	// Update status to Deleting if not already
	if err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		current, err := r.readDeletingUser(ctx, user)
		if err != nil || current.Status.State == "Deleting" {
			return err
		}
		current.Status.State = "Deleting"
		current.Status.Reason = "Starting user deletion process"
		return r.Update(ctx, current)
	}); err != nil {
		return err
	}

	// Clean up user resources
	err := r.cleanupUserResources(ctx, user)
	if err != nil {
		klog.Errorf("failed to cleanup user resources: %v", err)
		return err
	}
	// wait for user-space, user-system namespace to be deleted
	userspaceNs := fmt.Sprintf("user-space-%s", user.Name)
	userSystemNs := fmt.Sprintf("user-system-%s", user.Name)
	return utilwait.PollUntilContextTimeout(ctx, 2*time.Second, 5*time.Minute, true, func(ctx context.Context) (bool, error) {
		if _, err := r.readDeletingUser(ctx, user); err != nil {
			return false, err
		}
		for _, name := range []string{userspaceNs, userSystemNs} {
			err := r.apiReader.Get(ctx, types.NamespacedName{Name: name}, &corev1.Namespace{})
			if !apierrors.IsNotFound(err) {
				return false, err
			}
		}
		return true, nil
	})
}

func (r *UserController) createUserResources(ctx context.Context, user *iamv1alpha2.User) error {
	// Create user using userspace manager
	klog.Infof("creating user resources for %s", user.Name)

	// create globalrolebinding
	globalRoleBinding := iamv1alpha2.GlobalRoleBinding{
		TypeMeta: metav1.TypeMeta{
			APIVersion: iamv1alpha2.SchemeGroupVersion.String(),
			Kind:       iamv1alpha2.ResourceKindGlobalRoleBinding,
		},
		ObjectMeta: metav1.ObjectMeta{
			Name: user.Name,
		},
		RoleRef: rbacv1.RoleRef{
			APIGroup: iamv1alpha2.SchemeGroupVersion.String(),
			Kind:     iamv1alpha2.ResourceKindGlobalRole,
			Name:     getGlobalRole(user.Annotations[users.UserAnnotationOwnerRole]),
		},
		Subjects: []rbacv1.Subject{
			{
				APIGroup: iamv1alpha2.SchemeGroupVersion.String(),
				Kind:     iamv1alpha2.ResourceKindUser,
				Name:     user.Name,
			},
		},
	}
	err := r.Create(ctx, &globalRoleBinding)
	if err != nil && !apierrors.IsAlreadyExists(err) {
		klog.Errorf("failed to create gloabalrolebinding %v", err)
		return err
	}

	err = r.createNamespace(ctx, user)
	if err != nil {
		klog.Errorf("failed to create namespace %v", err)
		return err
	}

	ksClient, err := kubernetes.NewForConfig(r.KubeConfig)
	if err != nil {
		klog.Errorf("make ksClient failed %v", err)
		return err
	}

	// copy ssl configmap to new userspace
	var applyCm *applyCorev1.ConfigMapApplyConfiguration
	creatorUser, err := utils.FindOwnerUser(r.Client, user)
	if err != nil {
		klog.Errorf("failed to find user with owner role %v", err)
		return err
	}

	ownerUserspace := fmt.Sprintf("user-space-%s", creatorUser.Name)
	nsName := fmt.Sprintf("user-space-%s", user.Name)
	sslConfig, err := ksClient.CoreV1().ConfigMaps(ownerUserspace).Get(ctx, "zone-ssl-config", metav1.GetOptions{})
	if err == nil && sslConfig != nil {
		sslConfig.Data["ephemeral"] = "true"

		applyCm = NewApplyConfigmap(nsName, sslConfig.Data)
		_, err = ksClient.CoreV1().ConfigMaps(nsName).Apply(ctx, applyCm, metav1.ApplyOptions{
			FieldManager: "application/apply-patch"})
		if err != nil {
			klog.Errorf("failed to apply configmap %v", err)
			return err
		}
	}

	err = r.createUserApps(ctx, user)
	if err != nil {
		klog.Errorf("failed to create user apps %v", err)
		return err
	}

	return nil
}

func (r *UserController) createNamespace(ctx context.Context, user *iamv1alpha2.User) error {

	// create namespace user-space-<user>
	userspaceNs := fmt.Sprintf("user-space-%s", user.Name)
	userSystemNs := fmt.Sprintf("user-system-%s", user.Name)
	creatorUser, err := utils.FindOwnerUser(r.Client, user)
	if err != nil {
		klog.Error(err)
		return err
	}

	// create user-space namespace
	ns := corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: userspaceNs,
			Annotations: map[string]string{
				creator: creatorUser.Name,
			},
			Finalizers: []string{
				namespaceFinalizer,
			},
		},
	}
	pin := os.Getenv("TRAFFIC_ENTRY_UID")
	if pin != "" {
		ns.Annotations[traffic.RuntimeTenant] = pin
		ns.Annotations[traffic.TenantUID] = string(user.UID)
		ns.Labels = map[string]string{security.NamespaceTypeLabel: security.UserSpace, security.NamespaceOwnerLabel: user.Name}
	}
	err = r.Create(ctx, &ns)
	if err != nil && !apierrors.IsAlreadyExists(err) {
		klog.Errorf("failed to create user-space namespace %v", err)
		return err
	}

	var live client.Client
	if pin != "" {
		live, err = client.New(r.KubeConfig, client.Options{Scheme: r.Scheme()})
		if err != nil {
			return err
		}
		if err = traffic.EnrollTenant(ctx, live, user, creatorUser.Name, types.UID(pin)); err != nil {
			return err
		}
	}

	// create user-system namespace
	userSystemNamespace := corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: userSystemNs,
			Annotations: map[string]string{
				"kubesphere.io/creator": "",
			},
			Finalizers: []string{
				namespaceFinalizer,
			},
		},
	}
	if pin != "" {
		userSystemNamespace.Labels = map[string]string{security.NamespaceTypeLabel: security.Internal, security.NamespaceOwnerLabel: user.Name}
		userSystemNamespace.Annotations[traffic.TenantUID] = string(user.UID)
	}
	err = r.Create(ctx, &userSystemNamespace)
	if err != nil && !apierrors.IsAlreadyExists(err) {
		klog.Errorf("failed to create user-system namespace %v", err)
		return err
	}
	if live != nil {
		var system corev1.Namespace
		if err := live.Get(ctx, client.ObjectKey{Name: userSystemNs}, &system); err != nil {
			return err
		}
		return mesh.BindTenantInputs(ctx, live, &system, user.Name, string(user.UID))
	}
	return nil
}

func (r *UserController) createUserApps(ctx context.Context, user *iamv1alpha2.User) error {
	creator := userspace.NewCreator(r.Client, r.KubeConfig, user.Name)
	_, _, err := creator.CreateUserApps(ctx)

	if err != nil {
		klog.Errorf("failed to create user apps %v", err)
		return err
	}
	return nil
}

func (r *UserController) cleanupUserResources(ctx context.Context, user *iamv1alpha2.User) error {
	deleter := userspace.NewDeleter(r.Client, r.KubeConfig, user.Name)
	return deleter.DeleteUserResource(ctx, func(ctx context.Context) error {
		_, err := r.readDeletingUser(ctx, user)
		return err
	})
}

func (r *UserController) checkClusterPodCapacity(ctx context.Context) (bool, error) {
	return users.CheckClusterPodCapacity(ctx, r.Client)
}

func (r *UserController) updateUserStatus(ctx context.Context, user *iamv1alpha2.User, state, reason string) error {
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		// Get the latest version of the user
		latestUser := &iamv1alpha2.User{}
		err := r.Get(ctx, types.NamespacedName{Name: user.Name}, latestUser)
		if err != nil {
			return err
		}

		latestUser.Status.State = iamv1alpha2.UserState(state)
		latestUser.Status.Reason = reason

		return r.Update(ctx, latestUser)
	})

}

func (r *UserController) directorySyncRequest(ctx context.Context, user *iamv1alpha2.User) (users.DirectoryCreateRequest, error) {
	olaresName := user.Annotations[users.UserAnnotationTerminusNameKey]
	if olaresName == "" {
		name, err := utils.ResolveOlaresName(ctx, r.Client, user.Name)
		if err != nil {
			return users.DirectoryCreateRequest{}, fmt.Errorf("resolve Olares Name for %s: %w", user.Name, err)
		}
		olaresName = string(name)
	}
	return users.DirectoryCreateRequest{
		Source: users.DirectorySourceCRDSync, Username: user.Name, OlaresName: olaresName, Email: user.Spec.Email,
		DisplayName: user.Spec.DisplayName, Role: user.Annotations[users.UserAnnotationOwnerRole],
		Creator: user.Annotations[users.AnnotationUserCreator], Password: user.Spec.InitialPassword, CRDUID: string(user.UID),
	}, nil
}

func (r *UserController) syncDirectoryUser(ctx context.Context, user *iamv1alpha2.User) error {
	if user.Annotations[users.UserAnnotationSyncToLldapKey] != "true" ||
		(user.Annotations[users.UserAnnotationSyncedToLldapKeyy] == "true" && user.Spec.InitialPassword == "") {
		return nil
	}
	request, err := r.directorySyncRequest(ctx, user)
	if err != nil {
		return err
	}
	created, err := r.directory.Create(ctx, request)
	if err != nil {
		return fmt.Errorf("sync user %s through Authelia: %w", user.Name, err)
	}
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		var current iamv1alpha2.User
		if err := r.Get(ctx, client.ObjectKey{Name: user.Name}, &current); err != nil {
			return err
		}
		if current.UID != user.UID || !current.DeletionTimestamp.IsZero() ||
			current.Annotations[users.UserAnnotationSyncToLldapKey] != "true" {
			return fmt.Errorf("user %s changed during directory sync", user.Name)
		}
		if existing := current.Annotations[users.DirectoryUUIDAnnotation]; existing != "" && existing != created.UUID {
			return fmt.Errorf("LLDAP UUID changed during sync for %s", user.Name)
		}
		if current.Annotations[users.UserAnnotationSyncedToLldapKeyy] == "true" &&
			current.Annotations[users.DirectoryUUIDAnnotation] == created.UUID && current.Spec.InitialPassword == "" {
			return nil
		}
		currentRequest, err := r.directorySyncRequest(ctx, &current)
		if err != nil {
			return err
		}
		if currentRequest != request {
			return fmt.Errorf("user %s attributes changed during directory sync", user.Name)
		}
		current.Annotations[users.DirectoryUUIDAnnotation] = created.UUID
		current.Annotations[users.UserAnnotationSyncedToLldapKeyy] = "true"
		current.Spec.InitialPassword = ""
		if err := r.Update(ctx, &current); err != nil {
			return err
		}
		*user = current
		return nil
	})
}

// UserCreateOption represents the options for creating a user
type UserCreateOption struct {
	Name         string
	OwnerRole    string
	DisplayName  string
	Email        string
	Password     string
	Description  string
	TerminusName string
}

func NewApplyConfigmap(namespace string, data map[string]string) *applyCorev1.ConfigMapApplyConfiguration {
	return &applyCorev1.ConfigMapApplyConfiguration{
		TypeMetaApplyConfiguration: applyMetav1.TypeMetaApplyConfiguration{
			Kind:       pointer.String("ConfigMap"),
			APIVersion: pointer.String(corev1.SchemeGroupVersion.String()),
		},
		ObjectMetaApplyConfiguration: &applyMetav1.ObjectMetaApplyConfiguration{
			Name:      pointer.String("zone-ssl-config"),
			Namespace: pointer.String(namespace),
		},
		Data: data,
	}
}

func getGlobalRole(role string) string {
	m := map[string]string{
		"owner":  "platform-admin",
		"admin":  "platform-admin",
		"normal": "workspaces-manager",
	}
	return m[role]
}
