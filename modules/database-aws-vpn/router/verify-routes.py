"""Read the dedicated router's kernel forwarding decision without sending traffic."""

import hashlib
import ipaddress
import json
import re
import subprocess
import sys
import time


POLICY_PATH = "/etc/unrent/vpn/route-observation.json"
IFACE = re.compile(r"[a-zA-Z0-9][a-zA-Z0-9_.-]{0,14}", re.ASCII)
PRIVATE = tuple(ipaddress.ip_network(cidr) for cidr in ("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"))
INSIDE = ipaddress.ip_network("169.254.0.0/16")
RULE_QUERY = ["-j", "-4", "rule", "show"]
# The lookups model source, destination, incoming interface and TCP. Rules using other selectors
# can take a different route for real packets, such as a port range on the client side.
REVIEWED_RULE_FIELDS = {"priority", "src", "dst", "iif", "ipproto", "table", "protocol"}


def read_policy(path):
    with open(path, encoding="utf-8") as source:
        document = source.read(4097)
    if len(document) > 4096:
        raise ValueError("oversize router policy")
    return json.loads(document)


def ipv4(value, ranges):
    if not isinstance(value, str):
        raise ValueError("expected an IPv4 address")
    address = ipaddress.IPv4Address(value)
    if not any(address in network for network in ranges):
        raise ValueError("address is outside the declared route scope")
    return str(address)


def bindings(entries, ranges, allow_direct=False):
    if not isinstance(entries, list) or not 1 <= len(entries) <= 2:
        raise ValueError("each side needs one or two reviewed interfaces")
    selected = {}
    for entry in entries:
        interface, gateway = entry["interface"], entry["gateway"]
        if not isinstance(interface, str) or not IFACE.fullmatch(interface) or interface in selected:
            raise ValueError("invalid or duplicate interface")
        selected[interface] = None if gateway is None and allow_direct else ipv4(gateway, ranges)
    return selected


def selected_next_hop(routes, destination, allowed):
    if not isinstance(routes, list) or len(routes) != 1 or not isinstance(routes[0], dict):
        return None
    route = routes[0]
    try:
        host = ipaddress.IPv4Network(route["dst"])
    except (KeyError, ValueError, TypeError):
        return None
    device = route.get("dev")
    if (
        host.prefixlen != 32
        or str(host.network_address) != destination
        or route.get("type", "unicast") != "unicast"
        or not isinstance(device, str)
        or device not in allowed
        or route.get("gateway") != allowed[device]
        or route.get("flags", []) not in ([], ["onlink"])
        or "nhid" in route
        or "nexthops" in route
        or "via" in route
        or "encap" in route
    ):
        return None
    return device


def routing_rules_reviewed(rules):
    return isinstance(rules, list) and 1 <= len(rules) <= 64 and all(
        isinstance(rule, dict)
        and rule.keys() <= REVIEWED_RULE_FIELDS
        and type(rule.get("priority")) is int
        and type(rule.get("table")) in (str, int)
        for rule in rules
    )


def observe(policy, read_routes):
    aws = ipv4(policy["aws_ip"], PRIVATE)
    site = ipv4(policy["onprem_ip"], PRIVATE)
    port = policy["database_port"]
    lan = bindings(policy["lan"], PRIVATE, allow_direct=True)
    tunnels = bindings(policy["tunnels"], (INSIDE,))
    if aws == site or type(port) is not int or not 1 <= port <= 65535 or set(lan) & set(tunnels):
        raise ValueError("overlapping route scope or invalid database port")

    rules = read_routes(RULE_QUERY)
    if not routing_rules_reviewed(rules):
        return {"verified": False, "observations": [], "error": "unreviewed_routing_rules"}

    results = []
    for direction, source, destination, ingress, egress in (
        ("onprem_to_aws", site, aws, lan, tunnels),
        ("aws_to_onprem", aws, site, tunnels, lan),
    ):
        for interface in ingress:
            for role, transport in (("request", ["dport", str(port)]), ("reply", ["sport", str(port)])):
                argv = ["-j", "-4", "route", "get", "fibmatch", destination, "from", source, "iif", interface,
                        "ipproto", "tcp", *transport]
                device = selected_next_hop(read_routes(argv), destination, egress)
                results.append({"direction": direction, "ingress": interface, "role": role,
                                "egress": device, "verified": device is not None})
    if read_routes(RULE_QUERY) != rules:
        return {"verified": False, "observations": results, "error": "routing_rules_changed"}
    digest = hashlib.sha256(json.dumps(rules, sort_keys=True, separators=(",", ":")).encode()).hexdigest()
    return {"verified": all(entry["verified"] for entry in results), "observations": results, "rules_sha256": digest}


def kernel_routes(argv):
    response = subprocess.run(
        ["/usr/sbin/ip", *argv], check=True, capture_output=True, timeout=2, text=True,
        env={"LANG": "C", "PATH": "/usr/sbin:/usr/bin"},
    )
    if len(response.stdout) > 8192:
        raise ValueError("oversize kernel response")
    return json.loads(response.stdout)


def wait_for_verified_routes(read, now=time.monotonic, sleep=time.sleep):
    deadline = now() + 20
    previous = None
    while True:
        try:
            current = read()
        except subprocess.SubprocessError:
            current = {"verified": False, "observations": []}
        if now() >= deadline:
            return {**current, "verified": False, "error": current.get("error", "routes_did_not_converge")}
        if current["verified"] and current == previous:
            return current
        previous = current
        sleep(1)


def main():
    try:
        policy = read_policy(POLICY_PATH)
        result = wait_for_verified_routes(lambda: observe(policy, kernel_routes))
    except (OSError, subprocess.SubprocessError, ValueError, KeyError, TypeError):
        print(json.dumps({"verified": False, "error": "route_observation_unavailable"}))
        return 1
    print(json.dumps(result, separators=(",", ":")))
    return 0 if result["verified"] else 1


if __name__ == "__main__":
    sys.exit(main())
