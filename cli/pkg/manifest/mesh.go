package manifest

// MeshRepositories is shared by the release packager and the installer.
// Both architectures are required even when optional images can be skipped.
func MeshRepositories() []string {
	return []string{"app-service", "app-admission", "linkerd-pki-guardian", "bfl", "l4-bfl-proxy", "auth", "market-backend", "user-service", "integration-server", "files-server", "middleware-operator", "sys-event"}
}
