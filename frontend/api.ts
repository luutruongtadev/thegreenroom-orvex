import { createContext, useContext, useEffect, useState } from "react";
export type API = <T>(path: string, body?: unknown) => Promise<T>;
type HostFrame = Element & { orvexToken?: () => string | Promise<string> };
export const hostFrame =
  ["/modeler", "/inbox", "/"].includes(location.pathname) &&
  new URLSearchParams(location.search).get("embedded") === "1"
    ? (window.frameElement as HostFrame | null)
    : null;
export function client(tenant: string, jwt: string): API {
  return async (path, body) => {
    const token = hostFrame ? await hostFrame.orvexToken?.() : jwt;
    const res = await fetch(
      "/api/v1/tenants" +
        (tenant ? "/" + encodeURIComponent(tenant) : "") +
        path,
      {
        headers: {
          "Content-Type": "application/json",
          ...(token ? { Authorization: "Bearer " + token } : {}),
        },
        method: body ? "POST" : "GET",
        body: JSON.stringify(body),
        redirect: "error",
      },
    );
    const result = await res.json();
    if (!res.ok)
      throw Error(
        (result.Status ? result.Status + " · " : "") +
          (result.error || res.statusText),
      );
    return result;
  };
}
export const Session = createContext({
  api: client("", ""),
  tick: 0,
  refresh: () => {},
  tenant: "",
});
export function useData<T>(
  path: string,
  paused = false,
): { data?: T; error?: string } {
  const { api, tick } = useContext(Session);
  const [state, set] = useState<{ path: string; data?: T; error?: string }>({
    path: "",
  });
  useEffect(() => {
    if (paused) return;
    let active = true;
    api<T>(path)
      .then((data) => {
        if (active) set({ path, data });
      })
      .catch((err) => {
        if (active) set({ path, error: err.message });
      });
    return () => {
      active = false;
    };
  }, [api, path, tick, paused]);
  return state.path === path ? state : {};
}
export const timestamp = (s: string) =>
  !s || s.startsWith("0001") ? "—" : new Date(s).toLocaleString();
export function duration(start: string, end: string) {
  const sec = Math.max(
    0,
    Math.floor((Date.parse(end) - Date.parse(start)) / 1000),
  );
  return sec >= 86400
    ? Math.floor(sec / 86400) + "d " + (Math.floor(sec / 3600) % 24) + "h"
    : sec >= 3600
      ? Math.floor(sec / 3600) + "h " + (Math.floor(sec / 60) % 60) + "m"
      : sec >= 60
        ? Math.floor(sec / 60) + "m " + (sec % 60) + "s"
        : sec + "s";
}
export type Page = {
  version?: number;
  id?: string;
  status?: string;
  node?: string;
};
export function navigate(page: Page) {
  const u = new URL(location.href);
  for (const k of ["id", "version", "status", "node"] as const) {
    const v = page[k];
    if (v) u.searchParams.set(k, String(v));
    else u.searchParams.delete(k);
  }
  history.pushState(null, "", u);
  dispatchEvent(new PopStateEvent("popstate"));
}
