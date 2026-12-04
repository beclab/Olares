local engine = "org.olares.bluetooth-audio"

local graph = ObjectManager {
  Interest { type = "device" },
  Interest { type = "client" },
  Interest { type = "node" },
}

graph:activate()

local function matching_object(kind, id)
  if not id then
    return nil
  end
  for object in graph:iterate(Interest { type = kind }) do
    if tonumber(object["bound-id"]) == tonumber(id) then
      return object
    end
  end
  return nil
end

local function same_host_process(first_id, second_id)
  if not first_id or not second_id then
    return false
  end
  if first_id == second_id then
    return true
  end
  local first = matching_object("client", first_id)
  local second = matching_object("client", second_id)
  local pid = first and first:get_property("pipewire.sec.pid")
  local uid = first and first:get_property("pipewire.sec.uid")
  return second and pid and uid and
    second:get_property("pipewire.sec.pid") == pid and
    second:get_property("pipewire.sec.uid") == uid
end

local function bluez_node_path(node)
  local device = matching_object("device", node:get_property("device.id"))
  if not device or device:get_property("device.api") ~= "bluez5" then
    return nil
  end
  local owner = device:get_property("client.id")
  if not same_host_process(owner, node:get_property("client.id")) then
    return nil
  end
  if node:get_property("api.bluez5.internal") == "true" then
    return nil
  end
  return device:get_property("api.bluez5.path")
end

local function collect_grant(client)
  if client:get_property("pipewire.sec.engine") ~= engine then
    return nil
  end
  local scope = client:get_property("pipewire.sec.instance-id")
  scope = scope and scope:match("^g%-([0-9a-f]+)$")
  local grant = client:get_property("pipewire.sec.app-id")
  if not scope or not scope:match("^[0-9a-f]+$") or #scope ~= 64 or not grant then
    return nil
  end
  local devices = {}
  if grant == "-" and scope == string.rep("0", 64) then
    return devices
  end
  local count = 0
  for entry in grant:gmatch("[^,]+") do
    local direction, path, address = entry:match(
      "^([rw])(/org/bluez/hci%d+/dev_([%x_]+))$")
    if not direction or not address:match("^%x%x_%x%x_%x%x_%x%x_%x%x_%x%x$") then
      return nil
    end
    devices[direction .. path] = true
    count = count + 1
  end
  if count == 0 then
    return nil
  end
  return devices
end

local function permits(devices, node, direction)
  local path = bluez_node_path(node)
  return path and devices[direction .. path] == true
end

local function stream_manager(client, devices)
  local manager = PermissionManager()
  manager:set_default_permissions(Perm.NONE)
  manager:set_core_permissions(Perm.RWX)
  manager:add_interest_match_simple(Perm.R, Interest {
    type = "factory",
    Constraint { "factory.name", "=", "client-node" },
  })
  manager:add_interest_match(function(_, _, object)
    if object["bound-id"] == client["bound-id"] then
      return Perm.RX
    end
    return Perm.NONE
  end, Interest { type = "client" })

  -- Read active profile and identity of the granted headset without giving
  -- native clients permission to change profiles or routes.
  manager:add_interest_match(function(_, _, device)
    local path = device:get_property("api.bluez5.path")
    if device:get_property("device.api") == "bluez5" and path and
      (devices["r" .. path] or devices["w" .. path]) then
      return Perm.R
    end
    return Perm.NONE
  end, Interest { type = "device" })

  manager:add_interest_match(function(_, _, node)
    local class = node:get_property("media.class")
    if (class == "Audio/Source" and permits(devices, node, "r")) or
      (class == "Audio/Sink" and permits(devices, node, "w")) then
      return Perm.R
    end
    return Perm.NONE
  end, Interest { type = "node" })

  -- Match ports independently to avoid granting sink monitor outputs to
  -- playback-only workloads. Owned client nodes and ports already have the
  -- permissions the server grants by ownership.
  manager:add_interest_match(function(_, _, port)
    local node = matching_object("node", port:get_property("node.id"))
    if not node then
      return Perm.NONE
    end
    local direction = port:get_property("port.direction")
    local class = node:get_property("media.class")
    if (direction == "out" and class == "Audio/Source" and permits(devices, node, "r")) or
      (direction == "in" and class == "Audio/Sink" and permits(devices, node, "w")) then
      return Perm.R
    end
    return Perm.NONE
  end, Interest { type = "port" })
  return manager
end

SimpleEventHook {
  name = "client/find-olares-bluetooth-audio",
  before = "client/find-config-access",
  interests = { EventInterest { Constraint { "event.type", "=", "select-access" } } },
  execute = function(event)
    local client = event:get_subject()
    local devices = collect_grant(client)
    if devices then
      event:set_data("permission-manager", stream_manager(client, devices))
      event:set_data("effective-access", engine)
    end
  end,
}:register()

local function linkable_node(item)
  if not item then
    return nil
  end
  -- WirePlumber 0.5 uses SiLinkable SessionItems, while newer linking
  -- policy uses WpStream events.
  if item.get_node_bound_id then
    return matching_object("node", item:get_node_bound_id())
  end
  local properties = item.properties
  return properties and matching_object("node", properties["node.id"])
end

-- A privileged WirePlumber hook must not move a restricted stream to an
-- ungranted device, including when a requested target goes offline.
SimpleEventHook {
  name = "linking/authorize-olares-bluetooth-audio",
  after = "linking/get-filter-from-target",
  before = "linking/prepare-link",
  interests = { EventInterest { Constraint { "event.type", "=", "select-target" } } },
  execute = function(event)
    local stream = event:get_subject()
    local node = linkable_node(stream)
    local client = node and matching_object("client", node:get_property("client.id"))
    if not client or client:get_property("pipewire.sec.engine") ~= engine then
      return
    end
    local devices = collect_grant(client)
    local target = event:get_data("target")
    local target_node = linkable_node(target)
    local media_class = node:get_property("media.class")
    local target_class = target_node and target_node:get_property("media.class")
    local selected = node:get_property("target.object")
    if not devices or not target_node or not selected or
      (selected ~= target_node:get_property("object.serial") and
        selected ~= target_node:get_property("node.name") and
        selected ~= target_node:get_property("object.path")) then
      event:stop_processing()
      return
    end
    if not ((media_class == "Stream/Input/Audio" and target_class == "Audio/Source" and
      permits(devices, target_node, "r")) or
      (media_class == "Stream/Output/Audio" and target_class == "Audio/Sink" and
        permits(devices, target_node, "w"))) then
      event:stop_processing()
    end
  end,
}:register()
