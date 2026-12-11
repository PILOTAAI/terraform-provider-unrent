import importlib.util
import pathlib
import unittest


SCRIPT = pathlib.Path(__file__).resolve().parent.parent / "router" / "verify-routes.py"
SPEC = importlib.util.spec_from_file_location("verify_routes", SCRIPT)
VERIFIER = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(VERIFIER)

AWS = "10.10.1.25"
ONPREM = "10.20.1.25"
TUNNEL = "unrentvpn2"
PEER = "169.254.41.1"
RULES = [{"priority": priority, "src": "all", "table": table} for priority, table in (
    (0, "local"), (32766, "main"), (32767, "default"),
)]
POLICY = {
    "aws_ip": AWS,
    "onprem_ip": ONPREM,
    "database_port": 5432,
    "lan": [{"interface": "ens4", "gateway": None}, {"interface": "ens5", "gateway": "10.22.1.1"}],
    "tunnels": [{"interface": "unrentvpn1", "gateway": "169.254.40.1"}, {"interface": TUNNEL, "gateway": PEER}],
}


def good_route(argv):
    if argv == ["-j", "-4", "rule", "show"]:
        return RULES
    if argv[5] == AWS:
        return [{"dst": AWS, "dev": TUNNEL, "gateway": PEER}]
    return [{"dst": ONPREM + "/32", "dev": "ens5", "gateway": "10.22.1.1"}]


class RouteObservationTest(unittest.TestCase):
    def test_repair_requires_two_stable_rounds_of_route_observations(self):
        observations = iter([
            {"verified": False, "observations": []},
            {"verified": True, "observations": [{"egress": "unrentvpn1"}]},
            {"verified": True, "observations": [{"egress": "unrentvpn2"}]},
            {"verified": True, "observations": [{"egress": "unrentvpn2"}]},
        ])
        elapsed = []
        result = VERIFIER.wait_for_verified_routes(
            lambda: next(observations), now=lambda: len(elapsed), sleep=elapsed.append,
        )
        self.assertEqual(result, {"verified": True, "observations": [{"egress": "unrentvpn2"}]})
        self.assertEqual(elapsed, [1, 1, 1])

    def test_repair_with_unresolved_routes_returns_a_failed_observation(self):
        observations = iter([
            {"verified": False, "observations": []},
            {"verified": True, "observations": [{"egress": "unrentvpn2"}]},
        ])
        times = iter([0, 1, 21])
        result = VERIFIER.wait_for_verified_routes(lambda: next(observations), now=lambda: next(times), sleep=lambda _: None)
        self.assertFalse(result["verified"])
        self.assertEqual(result["error"], "routes_did_not_converge")

    def test_exact_forward_and_return_routes_with_standby_links(self):
        calls = []

        def read(argv):
            calls.append(argv)
            return good_route(argv)

        proof = VERIFIER.observe(POLICY, read)
        self.assertTrue(proof["verified"])
        self.assertEqual(len(calls), 10)
        self.assertEqual(calls[0], ["-j", "-4", "rule", "show"])
        self.assertEqual(calls[-1], calls[0])
        self.assertEqual(calls[1], ["-j", "-4", "route", "get", "fibmatch", AWS, "from", ONPREM,
                                    "iif", "ens4", "ipproto", "tcp", "dport", "5432"])
        self.assertIn(["-j", "-4", "route", "get", "fibmatch", ONPREM, "from", AWS,
                       "iif", TUNNEL, "ipproto", "tcp", "sport", "5432"], calls)
        self.assertEqual({entry["egress"] for entry in proof["observations"]}, {TUNNEL, "ens5"})

    def test_each_wrong_route_blocks_the_forwarding_claim(self):
        for drift in (
            {"dst": "default"},
            {"dst": "10.10.1.0/24"},
            {"type": "blackhole"},
            {"dev": "eth0"},
            {"gateway": "169.254.41.2"},
            {"flags": ["linkdown"]},
            {"nhid": 12},
            {"nexthops": [{"dev": TUNNEL}]},
            {"encap": {"type": "seg6"}},
        ):
            with self.subTest(drift=drift):
                def read(argv):
                    if argv[2] == "route" and argv[5] == AWS and argv[9] == "ens5" and argv[12] == "sport":
                        return [{**good_route(argv)[0], **drift}]
                    return good_route(argv)

                proof = VERIFIER.observe(POLICY, read)
                self.assertFalse(proof["verified"])
                failures = [entry for entry in proof["observations"] if not entry["verified"]]
                self.assertEqual(failures, [{"direction": "onprem_to_aws", "ingress": "ens5",
                                             "role": "reply", "egress": None, "verified": False}])

    def test_refuses_rules_that_could_divert_a_client_port_or_mark(self):
        for selector in ({"sport": "40000-49999"}, {"fwmark": "0x10"}, {"tos": "0x28"}):
            with self.subTest(selector=selector):
                def read(argv):
                    if argv[2] == "rule":
                        return [*RULES, {"priority": 100, "src": "all", "table": "100", **selector}]
                    return good_route(argv)

                result = VERIFIER.observe(POLICY, read)
                self.assertFalse(result["verified"])
                self.assertEqual(result["error"], "unreviewed_routing_rules")

    def test_route_lookups_must_be_bracketed_by_the_same_routing_rules(self):
        snapshots = iter([RULES, [*RULES, {"priority": 100, "src": ONPREM, "table": "100"}]])

        def read(argv):
            return next(snapshots) if argv[2] == "rule" else good_route(argv)

        proof = VERIFIER.observe(POLICY, read)
        self.assertFalse(proof["verified"])
        self.assertEqual(proof["error"], "routing_rules_changed")

    def test_refuses_an_invalid_configuration_before_a_lookup(self):
        def unexpected(_):
            self.fail("invalid policy reached ip")

        for policy in (
            {**POLICY, "database_port": "5432"},
            {**POLICY, "aws_ip": "8.8.8.8"},
            {**POLICY, "lan": [{"interface": TUNNEL, "gateway": None}]},
            {**POLICY, "tunnels": [{"interface": "--foo", "gateway": PEER}]},
        ):
            with self.subTest(policy=policy), self.assertRaises(ValueError):
                VERIFIER.observe(policy, unexpected)


if __name__ == "__main__":
    unittest.main()
