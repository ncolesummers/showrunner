# ADR 2's naming, type, presence, and data rules, checked by
# `weaver registry check`. See ADR 6.
package after_resolution

import rego.v1

# Every attribute key the upstream semantic conventions define.
upstream_keys contains a.key if {
	some dep in input.dependencies
	some a in dep.registry.attributes
}

# Every namespace prefix of every upstream key:
# "http.request.method" gives "http" and "http.request".
upstream_namespaces contains ns if {
	some k in upstream_keys
	parts := split(k, ".")
	count(parts) > 1
	some i in numbers.range(1, count(parts) - 1)
	ns := concat(".", array.slice(parts, 0, i))
}

# Fields the project defines. References to upstream fields are not here.
ours contains a if {
	some a in input.registry.attributes
}

# Every field reference in an event or a group, with its requirement level.
references contains attr if {
	some kind in ["spans", "events", "metrics", "attribute_groups"]
	some sig in input.registry[kind]
	some attr in sig.attributes
}

finding(id, msg, key) := {"id": id, "level": "violation", "message": msg, "context": {"attribute_key": key}}

last(key) := parts[count(parts) - 1] if parts := split(key, ".")

# A field of ours must not start with an upstream namespace or key. That
# rules out both a new namespace that exists upstream and a field placed
# inside an upstream one, such as http.retry_count.
deny contains finding("showrunner_upstream_namespace", sprintf("'%s' starts with '%s', which the semantic conventions already use.", [a.key, root]), a.key) if {
	some a in ours
	root := split(a.key, ".")[0]
	root in (upstream_namespaces | upstream_keys)
}

deny contains finding("showrunner_key_needs_namespace", sprintf("'%s' needs a namespace (at least one dot).", [a.key]), a.key) if {
	some a in ours
	not contains(a.key, ".")
}

deny contains finding("showrunner_level_not_snake_case", sprintf("Level '%s' of '%s' is not snake_case.", [c, a.key]), a.key) if {
	some a in ours
	some c in split(a.key, ".")
	not regex.match(`^[a-z][a-z0-9_]*$`, c)
}

deny contains finding("showrunner_ms_not_int", sprintf("'%s' ends in _ms and must be int.", [a.key]), a.key) if {
	some a in ours
	endswith(last(a.key), "_ms")
	a.type != "int"
}

deny contains finding("showrunner_at_not_string", sprintf("'%s' ends in _at and must be an RFC 3339 string.", [a.key]), a.key) if {
	some a in ours
	endswith(last(a.key), "_at")
	not string_type(a.type)
}

# An enum resolves to an object of members, not to "string", so an enum whose
# values are all strings counts as a string.
string_type(t) if t == "string"

string_type(t) if {
	is_object(t)
	every m in t.members {
		is_string(m.value)
	}
}

int_enum(t) if {
	is_object(t)
	every m in t.members {
		is_number(m.value)
	}
}

# ADR 2 allows string, int, float, and bool, which Weaver calls string, int,
# double, and boolean. Arrays and other types are refused.
allowed_type(t) if t in {"int", "double", "boolean"}

allowed_type(t) if string_type(t)

allowed_type(t) if int_enum(t)

deny contains finding("showrunner_type_not_allowed", sprintf("'%s' has type %v, and ADR 2 allows only string, int, float, and bool.", [a.key, a.type]), a.key) if {
	some a in ours
	not allowed_type(a.type)
}

is_id(key) if last(key) == "id"

is_id(key) if endswith(last(key), "_id")

deny contains finding("showrunner_id_not_string", sprintf("'%s' is an identifier and must be string.", [a.key]), a.key) if {
	some a in ours
	is_id(a.key)
	not string_type(a.type)
}

# A name that says it holds a secret is refused. A secret under an innocent
# name still depends on review.
deny contains finding("showrunner_secret_name", sprintf("'%s' looks like it holds a secret.", [a.key]), a.key) if {
	some a in ours
	some word in ["token", "secret", "password"]
	contains(a.key, word)
}

# Upstream fields that hold personal data or can hold a token. The process
# removes them before export, so no event may list them.
personal(key) if key in {"client.address", "url.query"}

personal(key) if startswith(key, "network.peer.")

deny contains finding("showrunner_personal_data", sprintf("'%s' holds personal data or a token and must not be in a wide event.", [attr.key]), attr.key) if {
	some attr in references
	personal(attr.key)
}

# ADR 2 allows three presence levels. Weaver also has opt_in, which is not one.
allowed_level(level) if level in {"required", "recommended"}

allowed_level(level) if {
	is_object(level)
	object.keys(level) == {"conditionally_required"}
}

allowed_level(level) if {
	is_object(level)
	object.keys(level) == {"recommended"}
}

deny contains finding("showrunner_presence_level", sprintf("'%s' has a presence level ADR 2 does not allow: %v.", [attr.key, attr.requirement_level]), attr.key) if {
	some attr in references
	not allowed_level(attr.requirement_level)
}
