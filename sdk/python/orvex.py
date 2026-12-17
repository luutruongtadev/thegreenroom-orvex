"""Tenant-scoped synchronous Orvex client for Python 3.10+."""
import json
import re
from urllib.parse import quote, urlsplit
from urllib.request import build_opener, Request, HTTPRedirectHandler


class _NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None


class Orvex:
    def __init__(self, origin, tenant, token=lambda: ""):
        url = urlsplit(origin)
        if (url.scheme not in ("https", "http") or not url.hostname or
                url.username is not None or url.path not in ("", "/") or
                url.query or url.fragment or not re.fullmatch(r"[A-Za-z0-9_-]{1,64}", tenant)):
            raise ValueError("Invalid origin or tenant")
        self.base = origin.rstrip("/") + "/api/v1/tenants/" + tenant
        self.token = token
        self.http = build_opener(_NoRedirect())

    def _call(self, path, payload=None):
        jwt = self.token()
        headers = {"Content-Type": "application/json"}
        if jwt:
            headers["Authorization"] = "Bearer " + jwt
        data = None if payload is None else json.dumps(payload, allow_nan=False).encode()
        with self.http.open(Request(self.base + path, data, headers), timeout=20) as res:
            return json.load(res)

    def deploy(self, fmt, source, types=None):
        return self._call("/definitions", dict(Format=fmt, Source=source, Types=types or {}))

    def versions(self, process):
        return self._call("/definitions?process=" + quote(process, safe=""))

    def releases(self, process):
        return self._call("/releases?process=" + quote(process, safe=""))

    def _channel(self, env):
        if env not in ("dev", "staging", "production"):
            raise ValueError("Unknown environment")
        return "/releases/" + env

    def publish(self, env, version, expected_revision, reason, rollback=False):
        return self._call(self._channel(env), dict(Process=version["Process"],
                          Version=version["Version"], ExpectedRevision=expected_revision,
                          Reason=reason, Rollback=rollback))

    def start(self, env, process, key, variables=None):
        return self._call(self._channel(env) + "/start",
                          dict(Process=process, BusinessKey=key, Variables=variables or {}))

    def tasks(self):
        return self._call("/tasks")

    def complete(self, task, output=None):
        return self._call("/instances/" + quote(task["ID"], safe="") + "/complete",
                          dict(Revision=task["Revision"], Step=task["Step"], Output=output or {}))
