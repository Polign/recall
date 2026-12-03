"""server.json is what the MCP Registry publishes; the registry refuses what breaks its limits."""

import json
import pathlib
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[2]


class ServerJSON(unittest.TestCase):
    def test_description_fits_the_registry(self):
        doc = json.loads((ROOT / "server.json").read_text())
        # The registry answers 422 "expected length <= 100" on a longer one.
        self.assertLessEqual(len(doc["description"]), 100)

    def test_version_matches_the_python_package(self):
        doc = json.loads((ROOT / "server.json").read_text())
        pyproject = (ROOT / "python" / "pyproject.toml").read_text()
        self.assertIn(f'version = "{doc["version"]}"', pyproject)

    def test_package_is_the_pypi_package_at_the_same_version(self):
        doc = json.loads((ROOT / "server.json").read_text())
        (package,) = doc["packages"]
        self.assertEqual(package["registryType"], "pypi")
        self.assertEqual(package["identifier"], "polign-recall")
        self.assertEqual(package["version"], doc["version"])

    def test_package_command_exists(self):
        # A client runs `uvx <identifier> <arguments>`, so the package needs a
        # console script with the identifier's name.
        doc = json.loads((ROOT / "server.json").read_text())
        pyproject = (ROOT / "python" / "pyproject.toml").read_text()
        self.assertIn(f'\n{doc["packages"][0]["identifier"]} = "polign_recall.__main__:main"', pyproject)

    def test_pypi_readme_names_the_server(self):
        # The registry checks PyPI ownership by this line in the package README.
        doc = json.loads((ROOT / "server.json").read_text())
        readme = (ROOT / "python" / "README.md").read_text()
        self.assertIn(f'<!-- mcp-name: {doc["name"]} -->', readme)


if __name__ == "__main__":
    unittest.main()
