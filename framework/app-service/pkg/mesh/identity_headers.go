package mesh

// IdentityHeaders lists concrete identity headers consumed by Olares receivers.
// Both entry and workload-only routes discard client-supplied values.
func IdentityHeaders() []any {
	return []any{"x-bfl-user", "x-caller-user", "x-caller-appid", "x-olares-caller-jwt", "remote-user", "remote-groups", "remote-name", "remote-email", "remote-access-token", "authelia-nonce"}
}
