# Copyright: Heimwright contributors
# GNU General Public License v3.0+ (see https://www.gnu.org/licenses/gpl-3.0.txt)
"""Reports progress to the Heimwright desktop app as one JSON object per line."""
from __future__ import annotations

import json
import sys

from ansible.plugins.callback import CallbackBase

DOCUMENTATION = """
name: heimwright
type: stdout
short_description: JSON lines for the Heimwright desktop app
description: Reports progress to the Heimwright desktop app.
"""

LIMIT = 20000


class CallbackModule(CallbackBase):
    CALLBACK_VERSION = 2.0
    CALLBACK_TYPE = "stdout"
    CALLBACK_NAME = "heimwright"

    def _emit(self, event, **data):
        sys.stdout.write(json.dumps({"event": event, **data}) + "\n")
        sys.stdout.flush()

    def _host(self, result, status):
        # Ansible has already removed no_log values from these results.
        data = getattr(result, "result", None) or getattr(result, "_result", None) or {}
        host = getattr(result, "host", None) or result._host
        task = getattr(result, "task", None) or result._task
        message = ""
        if status in ("failed", "unreachable", "ignored"):
            message = str(data.get("msg") or data.get("stderr") or "")
        self._emit("host", host=host.get_name(), task=task.get_name(), status=status, message=message[:LIMIT])

    def v2_playbook_on_task_start(self, task, is_conditional):
        self._emit("task", task=task.get_name())

    def v2_playbook_on_handler_task_start(self, task):
        self._emit("task", task=task.get_name())

    def v2_runner_on_ok(self, result):
        data = getattr(result, "result", None) or getattr(result, "_result", None) or {}
        self._host(result, "changed" if data.get("changed") else "ok")

    def v2_runner_on_failed(self, result, ignore_errors=False):
        self._host(result, "ignored" if ignore_errors else "failed")

    def v2_runner_on_unreachable(self, result):
        self._host(result, "unreachable")

    def v2_runner_on_skipped(self, result):
        self._host(result, "skipped")

    def v2_on_file_diff(self, result):
        data = getattr(result, "result", None) or getattr(result, "_result", None) or {}
        diffs = data.get("diff")
        if not diffs:
            return
        text = self._get_diff(diffs)
        if text:
            host = getattr(result, "host", None) or result._host
            task = getattr(result, "task", None) or result._task
            self._emit("diff", host=host.get_name(), task=task.get_name(), message=text[:LIMIT])

    def v2_playbook_on_stats(self, stats):
        self._emit("stats", hosts={h: stats.summarize(h) for h in sorted(stats.processed)})
