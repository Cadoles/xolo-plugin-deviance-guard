import os
import sys
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import modelprofile as model_profile  # noqa: E402


class ProfileTest(unittest.TestCase):
    def test_gives_the_three_settings(self):
        self.assertEqual(model_profile.settings('{"prior_user": 0.0733, "off_scope_above": 0.71, "scope_uncertain_above": 0.39}'), (0.0733, 0.71, 0.39))
        self.assertEqual(model_profile.settings('{"off_scope_above": 0.6}'), (0.02, 0.6, 0.25))
        self.assertEqual(model_profile.settings("{}"), (0.02, 0.75, 0.25))

    def test_refuses_what_the_plugin_refuses(self):
        for raw in ('{"off_scope_target": 0.7}', '{"off_scope_above": 1.2}', '{"scope_uncertain_above": 0}', '{"off_scope_above": "0.7"}',
                    '{"off_scope_above": true}', '{"scope_uncertain_above": 0.9}', '{"off_scope_above": 0.1}', '{"prior_user": 0.07}}',
                    "null", "[0.07]", "", '{"scope": "books"}', '{"suspicious_above": 0.6}'):
            with self.assertRaises(ValueError, msg=raw):
                model_profile.settings(raw)

    def test_the_profile_of_the_repository(self):
        path = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "model", "profile.json")
        if os.path.exists(path):
            model_profile.settings(open(path).read())


if __name__ == "__main__":
    unittest.main()
