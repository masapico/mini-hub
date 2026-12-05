// Application paths are relative to the configured deployment, never inferred
// from the current page (which may be a schedule detail or editor).
(() => {
    const basePath = document.documentElement.dataset.basePath || "";
    window.Minihub = Object.freeze({
        basePath,
        url: (path) => basePath + path,
        path: () => location.pathname.slice(basePath.length),
        websocketURL: () => `${location.protocol === "https:" ? "wss" : "ws"}://${location.host}${basePath}/api/realtime`,
        // Preserve the existing root keys while separating installations on one host.
        storageKey: (key) => basePath ? `${key}:base:${basePath}` : key,
        // Where to go after signing in. Only same-origin paths of this
        // deployment are allowed: schedules, the admin page, and the
        // OpenID Provider continuing a pending authorization request.
        loginReturnURL: (next) => {
            const home = basePath + "/";
            if (!next || !next.startsWith(basePath + "/") || next.startsWith("//") || next.includes("\\")) return home;
            let target;
            try {
                target = new URL(next, location.origin);
            } catch (_) {
                return home;
            }
            if (target.origin !== location.origin || !target.pathname.startsWith(basePath + "/")) return home;
            const path = target.pathname.slice(basePath.length);
            if (path === "/schedules" || path.startsWith("/schedules/") || path === "/admin") {
                return target.pathname + target.search + target.hash;
            }
            if (path === "/oidc/login" && !target.hash && /^\?authRequestID=[0-9a-f]{32}$/.test(target.search)) {
                return target.pathname + target.search;
            }
            return home;
        },
    });
})();
