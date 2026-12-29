package wizard

import (
	"time"

	"bytetrade.io/web3os/bfl/pkg/constants"
	iam "github.com/beclab/api/iam/v1alpha2"
)

const (
	NetworkStartedAt   = "bytetrade.io/network-activation-started-at"
	ProxyCrashLoop     = "proxy_crash_loop"
	ProxyTimeout       = "proxy_timeout"
	EntryTimeout       = "entry_timeout"
	CertificateTimeout = "certificate_timeout"
)

// StartNetwork records an attempt on the User so resyncs and BFL restarts
// cannot reset the deadline. UpdateUser may reload a newer object on conflict.
func StartNetwork(expected *iam.User, now time.Time) func(*iam.User) {
	return func(u *iam.User) {
		// Only an already running legacy attempt may acquire a missing timestamp
		// after a zone has been set. Never restart a provisioned account.
		if !sameAttempt(expected, u) || (u.Annotations[constants.UserAnnotationZoneKey] != "" &&
			u.Annotations[constants.UserTerminusWizardStatus] != string(constants.NetworkActivating)) {
			return
		}
		if u.Annotations == nil {
			u.Annotations = make(map[string]string)
		}
		u.Annotations[constants.UserTerminusWizardStatus] = string(constants.NetworkActivating)
		u.Annotations[NetworkStartedAt] = now.UTC().Format(time.RFC3339Nano)
		delete(u.Annotations, constants.UserTerminusWizardError)
	}
}

func sameAttempt(expected, u *iam.User) bool {
	return u.UID == expected.UID && u.DeletionTimestamp == nil &&
		u.Annotations[constants.UserTerminusWizardStatus] == expected.Annotations[constants.UserTerminusWizardStatus] &&
		u.Annotations[NetworkStartedAt] == expected.Annotations[NetworkStartedAt]
}

// FinishNetwork ignores delayed workers from a previous attempt or tenant.
func FinishNetwork(expected *iam.User, zone, failure string) func(*iam.User) {
	return func(u *iam.User) {
		if !sameAttempt(expected, u) || u.Annotations[constants.UserTerminusWizardStatus] != string(constants.NetworkActivating) {
			return
		}
		delete(u.Annotations, NetworkStartedAt)
		if failure != "" {
			u.Annotations[constants.UserTerminusWizardStatus] = string(constants.NetworkActivateFailed)
			u.Annotations[constants.UserTerminusWizardError] = failure
			return
		}
		if zone != "" {
			u.Annotations[constants.UserAnnotationZoneKey] = zone
			u.Annotations[constants.UserAnnotationIsEphemeral] = "false"
		}
		u.Annotations[constants.UserTerminusWizardStatus] = string(constants.WaitResetPassword)
		delete(u.Annotations, constants.UserTerminusWizardError)
	}
}

// The setup endpoint is public. Never forward free-form errors or provider responses.
func NetworkFailure(u *iam.User) string {
	if u.Annotations[constants.UserTerminusWizardStatus] == string(constants.NetworkActivateFailed) {
		switch code := u.Annotations[constants.UserTerminusWizardError]; code {
		case ProxyCrashLoop, ProxyTimeout, EntryTimeout, CertificateTimeout:
			return code
		}
	}
	return ""
}
