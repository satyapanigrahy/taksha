import unittest

from tak.catalog import Catalog


class CatalogTests(unittest.TestCase):
    def setUp(self):
        self.c = Catalog.load()

    def test_loads_and_every_integration_has_keywords(self):
        self.assertGreaterEqual(len(self.c.integrations), 40)
        for i in self.c.integrations:
            self.assertTrue(self.c.match["keywords"].get(i["id"]), i["id"])

    def test_detects_specific_service_and_cloud(self):
        d = self.c.detect("connect orders to postgres on aws")
        self.assertEqual(d.clouds, ["aws"])
        self.assertIn("aws-rds-postgres", d.specific)

    def test_generic_word_matches_a_category(self):
        d = self.c.detect("add a queue")
        self.assertTrue(any(i["category"] == "queue" for i in d.candidates))

    def test_unsupported_technology_is_reported(self):
        self.assertEqual(self.c.detect("use oracle and rabbitmq").unsupported, ["oracle", "rabbitmq"])

    def test_nothing_to_connect(self):
        d = self.c.detect("rename a variable")
        self.assertEqual((d.candidates, d.unsupported), ([], []))


if __name__ == "__main__":
    unittest.main()
