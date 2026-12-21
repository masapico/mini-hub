// Admin page shell: the small part of the chat page's helpers that the admin
// views need, plus hash routing (#users/<id>, #groups/<id>, ...) so a
// selection survives reloads and the Back button works.
const S = {
        basePath: Minihub.basePath,
        csrf: "",
        me: null,
        channels: [],
        channel: null,
        msgs: [],
        groups: new Map(),
        directory: new Map(),
        aiAccounts: [],
        managedAIAccounts: [],
        selectedAIID: "",
    },
    $ = (x) => document.getElementById(x),
    nameSegmenter = typeof Intl.Segmenter === "function"
        ? new Intl.Segmenter("ja", { granularity: "grapheme" }) : null,
    ini = (x) => {
        const name = (x || "").trim() || "?";
        const first = (value) => nameSegmenter
            ? nameSegmenter.segment(value)[Symbol.iterator]().next().value.segment
            : Array.from(value)[0];
        return first(first(name).toUpperCase());
    };

async function api(path, o = {}) {
    const method = o.method || "GET",
        body = o.body && typeof o.body !== "string" ? JSON.stringify(o.body) : o.body,
        headers = {
            ...(o.body ? { "Content-Type": "application/json" } : {}),
            ...(S.csrf && !["GET", "HEAD"].includes(method) ? { "X-CSRF-Token": S.csrf } : {}),
        };
    let r;
    try {
        r = await fetch(Minihub.url(path), { ...o, headers, body });
    } catch (_) {
        throw Error("通信に失敗しました。ネットワーク接続を確認して、もう一度お試しください");
    }
    const nextCSRF = r.headers.get("X-CSRF-Token");
    if (nextCSRF) S.csrf = nextCSRF;
    if (r.status === 204) return;
    const b = await r.json().catch(() => ({ error: "サーバーからの応答を読み取れませんでした" }));
    if (r.status === 401) {
        location.replace(Minihub.url("/login?next=" + encodeURIComponent(Minihub.url("/admin") + location.hash)));
        throw Error("セッションの有効期限が切れました");
    }
    if (!r.ok) throw Error(b.error || "操作に失敗しました。もう一度お試しください");
    return b;
}

function note(x, e = false) {
    const type = typeof e === "string" ? e : e ? "danger" : "success";
    const n = document.createElement("div");
    n.className = `toast tc-toast tc-toast-${type} align-items-center border-0`;
    n.setAttribute("role", type === "danger" ? "alert" : "status");
    n.setAttribute("aria-live", type === "danger" ? "assertive" : "polite");
    n.innerHTML = '<div class="d-flex"><div class="toast-body"></div><button type="button" class="btn-close btn-close-white me-2 m-auto" data-bs-dismiss="toast" aria-label="閉じる"></button></div>';
    n.querySelector(".toast-body").textContent = x;
    $("toastContainer").append(n);
    const toast = new bootstrap.Toast(n, { delay: ["warning", "danger"].includes(type) ? 7000 : 3500 });
    n.addEventListener("hidden.bs.toast", () => n.remove());
    toast.show();
}

async function loadGroups() {
    const groups = await api("/api/groups");
    S.groups = new Map(groups.map((group) => [group.id, group.name]));
    S.groupKinds = new Map(groups.map((group) => [group.id, group.kind || ""]));
    // Each checklist lists one kind: organization groups ("") or roles ("role").
    // Checked boxes stay checked across reloads.
    document.querySelectorAll(".group-select").forEach((list) => {
        const selected = new Set(selectedGroups(list.id));
        const kind = list.dataset.groupKind || "";
        const rows = groups.filter((group) => (group.kind || "") === kind)
            .map((group) => groupCheckRow(group.id, group.name, group.id, selected.has(group.id)));
        list.replaceChildren(...(rows.length ? rows : [groupListEmpty(kind === "role" ? "登録されているロールはありません" : "登録されているグループはありません")]));
    });
    return groups;
}

// groupCheckRow is one checkbox row of a group checklist: clicking toggles it.
function groupCheckRow(id, name, note, checked) {
    const label = document.createElement("label");
    label.className = "group-check-row";
    label.innerHTML = '<input class="form-check-input" type="checkbox"><span></span><small></small>';
    const input = label.querySelector("input");
    input.value = id;
    input.checked = checked;
    label.querySelector("span").textContent = name;
    label.querySelector("small").textContent = note;
    return label;
}
function groupListEmpty(text) {
    const empty = document.createElement("div");
    empty.className = "group-list-empty";
    empty.textContent = text;
    return empty;
}
const selectedGroups = (id) => Array.from($(id).querySelectorAll("input[type='checkbox']:checked"), (input) => input.value);

async function loadChannels() {
    await loadGroups();
    if (!S.directory.size) {
        const users = await api("/api/users/directory");
        S.directory = new Map(users.map((user) => [user.id, user.name]));
    }
    S.channels = await api("/api/channels");
}

async function reloadAIAccounts() {
    S.aiAccounts = await api("/api/ai-accounts").catch(() => []);
    return S.aiAccounts;
}

// The admin page has no open chat channel; these keep shared code simple.
const select = async () => {};
const closeMainMentionMenu = () => {};
const stopTyping = () => {};

// --- Routing -------------------------------------------------------------
const panes = ["users", "groups", "roles", "channels", "ai", "webhooks", "apps"];
// Roles are groups of kind "role"; they share the groups section.
const paneSection = (pane) => pane === "roles" ? "groups" : pane;
let currentPane = "", routing = false;

function parseHash() {
    const [pane, ...rest] = location.hash.replace(/^#/, "").split("/");
    const id = rest.length ? decodeURIComponent(rest.join("/")) : "";
    return panes.includes(pane) ? { pane, id } : { pane: "users", id: "" };
}

function hashFor(pane, id) {
    return "#" + pane + (id ? "/" + encodeURIComponent(id) : "");
}

function webhookNoticeVisible() {
    return !!$("webhookCreatedNotice") && !$("webhookCreatedNotice").classList.contains("hidden");
}

function appSecretNoticeVisible() {
    return !!$("appSecretNotice") && !$("appSecretNotice").classList.contains("hidden");
}

// canLeave asks before discarding unsaved channel membership edits, a
// webhook URL or a client secret that cannot be shown again.
function canLeave(nextPane, nextID) {
    if (currentPane === "channels" && (nextPane !== "channels" || nextID !== (S.managedChannelDetail?.id || "")))
        if (!confirmMembershipDiscard()) return false;
    if (currentPane === "webhooks" && webhookNoticeVisible())
        return window.confirm("表示中のWebhook URLは再表示できません。控えましたか？移動すると閉じます。");
    if (currentPane === "apps" && appSecretNoticeVisible() && (nextPane !== "apps" || nextID !== S.selectedAppID))
        return window.confirm("表示中のクライアントシークレットは再表示できません。控えましたか？移動すると閉じます。");
    return true;
}

window.MinihubAdmin = {
    // selected records the item a view selected, so Back returns to it.
    selected(pane, id) {
        if (pane !== currentPane) return;
        const target = hashFor(pane, id);
        if (location.hash === target) return;
        if (routing) history.replaceState(null, "", target);
        else history.pushState(null, "", target);
        lastHash = target;
    },
};
let lastHash = "";

async function route() {
    let { pane, id } = parseHash();
    if (lastHash && location.hash !== lastHash && !canLeave(pane, id)) {
        history.pushState(null, "", lastHash);
        return;
    }
    routing = true;
    lastHash = location.hash || hashFor(pane, id);
    try {
        // A group link under the wrong menu (an old bookmark, or a kind change)
        // opens under the menu that matches the group's kind.
        if ((pane === "groups" || pane === "roles") && id) {
            await loadGroups();
            const kind = S.groupKinds.get(id);
            if (kind !== undefined && (kind === "role") !== (pane === "roles")) {
                pane = kind === "role" ? "roles" : "groups";
                history.replaceState(null, "", hashFor(pane, id));
                lastHash = location.hash;
            }
        }
        currentPane = pane;
        const section = paneSection(pane);
        for (const name of new Set(panes.map(paneSection))) $(`pane-${name}`).hidden = name !== section;
        for (const name of panes) {
            const link = document.querySelector(`[data-pane-link="${name}"]`);
            if (name === pane) link.setAttribute("aria-current", "page");
            else link.removeAttribute("aria-current");
        }
        const views = window.MinihubAdminViews;
        if (pane === "users") await views.openUsers(id);
        else if (pane === "groups" || pane === "roles") await views.openGroups(id, pane === "roles" ? "role" : "");
        else if (pane === "channels") { await loadChannels(); await openChannelManagement(id); }
        else if (pane === "ai") await views.openAI(id);
        else if (pane === "webhooks") { await loadChannels(); await views.openWebhooks(id); }
        else await views.openApps(id);
        document.title = `${document.querySelector(`[data-pane-link="${pane}"]`).textContent} · 管理画面 · ${document.body.dataset.workspaceTitle}`;
    } catch (error) {
        note(error.message, true);
    } finally {
        routing = false;
        lastHash = location.hash;
    }
}

window.addEventListener("beforeunload", (event) => {
    if ((typeof membershipDirty === "function" && membershipDirty()) || webhookNoticeVisible() || appSecretNoticeVisible()) event.preventDefault();
});

(async () => {
    try {
        const me = await api("/api/me");
        if (me.role !== "admin") {
            location.replace(Minihub.url("/"));
            return;
        }
        S.me = me;
        S.csrf = me.csrfToken;
        $("adminMe").textContent = me.name;
        // Client applications exist only when minihub is an OpenID Provider.
        document.querySelector('[data-pane-link="apps"]').hidden = !me.capabilities?.oidcProvider;
        await loadGroups();
        window.addEventListener("hashchange", route);
        await route();
    } catch (error) {
        note(error.message, true);
    }
})();
