import unittest

from sicoes_bot.service import matches_notice, normalize_text, notice_id


class MatchingTests(unittest.TestCase):
    def test_matching_is_case_and_accent_insensitive(self):
        notice = {"descripcion": "Servicio para Ingeniero Agrónomo"}
        self.assertTrue(matches_notice(notice, [("1", "ingeniero agronomo")], []))

    def test_matches_keyword_in_any_notice_field(self):
        notice = {"entidad": "Gobierno Municipal", "objeto": "Compra de insumos"}
        self.assertTrue(matches_notice(notice, [], ["municipal"]))

    def test_no_match_when_filters_are_absent(self):
        self.assertFalse(matches_notice({"titulo": "Obra"}, [], []))

    def test_notice_id_uses_stable_identifier_or_content_hash(self):
        self.assertEqual(notice_id({"id": 42, "name": "A"}), "42")
        self.assertEqual(notice_id({"name": "A"}), notice_id({"name": "A"}))

    def test_normalization_removes_accents_and_collapses_whitespace(self):
        self.assertEqual(normalize_text("  Árbol   Verde "), "arbol verde")


if __name__ == "__main__":
    unittest.main()
