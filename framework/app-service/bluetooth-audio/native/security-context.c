#include <errno.h>
#include <fcntl.h>
#include <signal.h>
#include <stdbool.h>
#include <stdio.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/un.h>
#include <unistd.h>

#include <pipewire/pipewire.h>
#include <pipewire/extensions/security-context.h>
#include <spa/utils/result.h>

struct endpoint {
	struct pw_main_loop *loop;
	struct pw_registry *registry;
	struct pw_security_context *security;
	int pending;
	int error;
};

static void registry_global(void *data, uint32_t id, uint32_t permissions,
                            const char *type, uint32_t version, const struct spa_dict *props)
{
	struct endpoint *endpoint = data;
	(void) permissions;
	(void) version;
	(void) props;
	if (!endpoint->security && strcmp(type, PW_TYPE_INTERFACE_SecurityContext) == 0) {
		endpoint->security = pw_registry_bind(endpoint->registry, id, type, PW_VERSION_SECURITY_CONTEXT, 0);
	}
}

static void core_done(void *data, uint32_t id, int seq)
{
	struct endpoint *endpoint = data;
	if (id == PW_ID_CORE && seq == endpoint->pending)
		pw_main_loop_quit(endpoint->loop);
}

static void core_error(void *data, uint32_t id, int seq, int result, const char *message)
{
	struct endpoint *endpoint = data;
	(void) id;
	(void) seq;
	fprintf(stderr, "PipeWire SecurityContext: %s (%d)\n", message, result);
	endpoint->error = result;
	pw_main_loop_quit(endpoint->loop);
}

static void quit(void *data, int signal)
{
	struct endpoint *endpoint = data;
	(void) signal;
	endpoint->error = -EINTR;
	pw_main_loop_quit(endpoint->loop);
}

static int sync_core(struct endpoint *endpoint, struct pw_core *core)
{
	endpoint->pending = pw_core_sync(core, PW_ID_CORE, 0);
	if (endpoint->pending < 0)
		return endpoint->pending;
	pw_main_loop_run(endpoint->loop);
	return endpoint->error;
}

static int listen_at(const char *path)
{
	struct sockaddr_un address = { .sun_family = AF_UNIX };
	size_t len = strlen(path);
	if (len < 2 || path[0] != '/' || len >= sizeof(address.sun_path))
		return -EINVAL;
	memcpy(address.sun_path, path, len + 1);

	int fd = socket(AF_UNIX, SOCK_STREAM | SOCK_CLOEXEC, 0);
	if (fd < 0)
		return -errno;
	if (bind(fd, (struct sockaddr *) &address, sizeof(address)) < 0) {
		int result = -errno;
		close(fd);
		return result;
	}
	if (listen(fd, SOMAXCONN) < 0) {
		int result = -errno;
		close(fd);
		unlink(path);
		return result;
	}
	return fd;
}

int main(int argc, char **argv)
{
	static const struct pw_core_events core_events = {
		PW_VERSION_CORE_EVENTS,
		.done = core_done,
		.error = core_error,
	};
	static const struct pw_registry_events registry_events = {
		PW_VERSION_REGISTRY_EVENTS,
		.global = registry_global,
	};
	struct spa_hook core_listener, registry_listener;
	struct endpoint endpoint = {0};
	int listen_fd = -1;
	int lifetime[2] = {-1, -1};
	int result = -EIO;

	if (argc != 5) {
		fprintf(stderr, "usage: bluetooth-audio-security-context MANAGER SOCKET SCOPE ALLOWLIST\n");
		return 2;
	}
	pw_init(&argc, &argv);
	endpoint.loop = pw_main_loop_new(NULL);
	if (!endpoint.loop)
		goto finish;
	struct pw_loop *loop = pw_main_loop_get_loop(endpoint.loop);
	pw_loop_add_signal(loop, SIGINT, quit, &endpoint);
	pw_loop_add_signal(loop, SIGTERM, quit, &endpoint);
	struct pw_context *context = pw_context_new(loop, NULL, 0);
	if (!context)
		goto finish;
	struct pw_core *core = pw_context_connect(context,
		pw_properties_new("remote.name", argv[1], "pipewire.remote.intention", "manager", NULL), 0);
	if (!core)
		goto finish;

	endpoint.registry = pw_core_get_registry(core, PW_VERSION_REGISTRY, 0);
	if (!endpoint.registry)
		goto finish;
	pw_core_add_listener(core, &core_listener, &core_events, &endpoint);
	pw_registry_add_listener(endpoint.registry, &registry_listener, &registry_events, &endpoint);
	result = sync_core(&endpoint, core);
	if (result < 0)
		goto finish;
	if (!endpoint.security) {
		result = -EOPNOTSUPP;
		goto finish;
	}

	listen_fd = listen_at(argv[2]);
	if (listen_fd < 0) {
		result = listen_fd;
		goto finish;
	}
	if (pipe2(lifetime, O_CLOEXEC) < 0) {
		result = -errno;
		goto finish;
	}
	const struct spa_dict_item properties[] = {
		SPA_DICT_ITEM_INIT(PW_KEY_ACCESS, "restricted"),
		SPA_DICT_ITEM_INIT("pipewire.sec.engine", "org.olares.bluetooth-audio"),
		SPA_DICT_ITEM_INIT("pipewire.sec.app-id", argv[4]),
		SPA_DICT_ITEM_INIT("pipewire.sec.instance-id", argv[3]),
	};
	result = pw_security_context_create(endpoint.security, listen_fd, lifetime[0],
		&SPA_DICT_INIT_ARRAY(properties));
	if (result >= 0)
		result = sync_core(&endpoint, core);
	if (result >= 0) {
		close(listen_fd);
		listen_fd = -1;
		pw_main_loop_run(endpoint.loop);
		result = endpoint.error;
	}
finish:
	if (listen_fd >= 0)
		close(listen_fd);
	if (lifetime[0] >= 0)
		close(lifetime[0]);
	if (lifetime[1] >= 0)
		close(lifetime[1]);
	unlink(argv[2]);
	if (result < 0 && result != -EINTR)
		fprintf(stderr, "create PipeWire SecurityContext: %s\n", spa_strerror(result));
	/* Releasing lifetime above makes the PipeWire server stop accepting. */
	return result < 0 && result != -EINTR ? 1 : 0;
}
