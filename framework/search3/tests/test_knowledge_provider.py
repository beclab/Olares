"""Render the additive platform contract without a cluster or user secrets."""
import pathlib
import subprocess
import tempfile
import unittest

import yaml

ROOT = pathlib.Path(__file__).resolve().parents[3]


class KnowledgeProviderContract(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.temp = tempfile.TemporaryDirectory(prefix="files-knowledge-chart-")
        chart = pathlib.Path(cls.temp.name)
        (chart / "templates").mkdir()
        (chart / "Chart.yaml").write_text("apiVersion: v2\nname: knowledge-contract\nversion: 0.0.1\n")
        for component in ("files", "search3"):
            base = ROOT / "framework" / component / ".olares/config/cluster/deploy"
            for filename in (f"{component}_provider.yaml", f"{component}_knowledge_provider.yaml"):
                (chart / "templates" / filename).write_text((base / filename).read_text())
        rendered = subprocess.check_output(["helm", "template", "knowledge", str(chart), "--namespace", "os-framework"], text=True)
        cls.objects = {(obj["kind"], obj["metadata"]["name"]): obj for obj in yaml.safe_load_all(rendered) if obj}

    @classmethod
    def tearDownClass(cls):
        cls.temp.cleanup()

    def test_exact_callers(self):
        for binding, namespace, service_account in (("router-files-knowledge", "router-shared", "default"), ("files-search3-knowledge", "os-framework", "files")):
            self.assertEqual(self.objects[("ClusterRoleBinding", binding)]["subjects"], [{"kind": "ServiceAccount", "name": service_account, "namespace": namespace}])

    def test_only_knowledge_paths(self):
        for component, prefix in (("files", "/knowledge/bases"), ("search3", "/internal/files-knowledge/bases")):
            role = self.objects[("ClusterRole", f"backend:{component}-knowledge")]
            # The deployed provider-proxy:0.1.2 reports verb=create for POST.
            self.assertEqual(role["rules"], [{"nonResourceURLs": [prefix, prefix + "/*"], "verbs": ["get", "create"]}])
            self.assertEqual(role["metadata"]["annotations"]["provider-registry-ref"], f"os-framework/{component}-knowledge-provider")
            svc = self.objects[("Service", f"{component}-knowledge-provider")]
            self.assertEqual(svc["spec"]["selector"], {"app": "system-provider"})

    def test_discovery_is_named_read_only(self):
        for consumer, target in (("router", "files"), ("files", "search3")):
            name = f"{consumer}-{target}-knowledge-discovery"
            rule = self.objects[("ClusterRole", name)]["rules"][0]
            self.assertEqual(rule["verbs"], ["get"])
            self.assertEqual(rule["resourceNames"], [f"backend:{target}-knowledge"])
            rule = self.objects[("Role", name)]["rules"][0]
            self.assertEqual(rule["verbs"], ["get"])
            self.assertEqual(rule["resourceNames"], [f"{target}-knowledge-provider"])

    def test_receivers_and_configuration(self):
        files = self.objects[("ConfigMap", "files-provider-nginx-config")]["data"]["files.conf"]
        search = self.objects[("ConfigMap", "search3-provider-nginx-config")]["data"]["search3.conf"]
        self.assertIn("files-knowledge-provider.os-framework.svc.cluster.local", files)
        self.assertIn("proxy_pass http://files-service.os-framework:8081", files)
        self.assertIn("search3-knowledge-provider.os-framework.svc.cluster.local", search)
        self.assertIn("/internal/files-knowledge/bases", search)
        for component, filename in (("files", "files_deploy.yaml"), ("search3", "search3_server_deploy.yaml")):
            source = (ROOT / "framework" / component / ".olares/config/cluster/deploy" / filename).read_text()
            self.assertEqual(source.count("name: OLARES_KNOWLEDGE_PRINCIPAL_URL"), 1)
            self.assertIn("9091/api/knowledge/principal", source)


if __name__ == "__main__":
    unittest.main()
