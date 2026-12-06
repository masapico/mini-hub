// Admin page: users, groups, channel creation, AI accounts and webhooks.
// Channel management itself lives in channel-management.js; page routing in
// admin-page.js.

const userIDRules = { reservedPrefix: "ai_" };
MinihubIDs.bindIDField($("cid"));
MinihubIDs.bindIDField($("gid"));
MinihubIDs.bindIDField($("newid"), userIDRules);
const syncAIIDField = MinihubIDs.bindIDField($("aiID"), { max: 61 });

// --- Channel Creation ---
$("addChannel").onclick = () => {
    const panel = $("channelCreatePanel"), open = panel.classList.contains("hidden");
    panel.classList.toggle("hidden", !open);
    $("addChannel").setAttribute("aria-expanded", String(open));
    if (open) $("cname").focus();
};
$("cancelChannelCreate").onclick = () => {
    $("channelForm").reset();
    $("channelCreatePanel").classList.add("hidden");
    $("addChannel").setAttribute("aria-expanded", "false");
    $("addChannel").focus();
};
$("channelForm").onsubmit = async (e) => {
    e.preventDefault();
    const submit = $("createChannelSubmit");
    if (submit.disabled) return;
    submit.disabled = true;
    submit.textContent = "作成中…";
    try {
        let c = await api("/api/channels", {
            method: "POST",
            body: JSON.stringify({
                id: $("cid").value.trim(),
                name: $("cname").value.trim(),
                type: $("ctype").value,
            }),
        });
        e.target.reset();
        $("channelCreatePanel").classList.add("hidden");
        $("addChannel").setAttribute("aria-expanded", "false");
        note("チャンネルを作成しました。続けて参加設定を変更できます。");
        try {
            await loadChannels();
            await openChannelManagement(c.id);
        } catch (error) {
            note(`作成は完了しましたが、画面の読み込みに失敗しました: ${error.message}`, true);
        }
    } catch (x) {
        note(x.message, true);
    } finally {
        submit.disabled = false;
        submit.textContent = "チャンネルを作成";
    }
};

// --- Groups, Channels & AI Accounts Management ---
S.groupItems = [];
// The groups pane serves two menus: organization groups (kind "") under
// "グループ" and roles (kind "role") under "アプリ権限".
S.groupKindFilter = "";
S.oidcClients = null;
const groupTexts = {
    "": {
        pane: "groups", title: "グループ", noun: "グループ", create: "新規作成",
        lead: "課・係などの所属を管理します。チャンネルの参加グループと @グループ メンションに使います。",
        empty: "グループが登録されていません", noMatch: "該当するグループはありません",
        pick: "左の一覧からグループを選択してください。", changeTo: "ロールに変更",
    },
    role: {
        pane: "roles", title: "アプリ権限", noun: "ロール", create: "ロールを作成",
        lead: "連携アプリ（SSO）へのログイン許可やアプリ内の権限に使うロールを管理します。チャンネルとメンションには使えません。",
        empty: "ロールが登録されていません", noMatch: "該当するロールはありません",
        pick: "左の一覧からロールを選択してください。", changeTo: "所属グループに変更",
    },
};
const groupText = () => groupTexts[S.groupKindFilter];
const groupsOfKind = () => S.groupItems.filter((group) => (group.kind || "") === S.groupKindFilter);
S.selectedGroupID = "";
S.groupDetail = null;

const groupMemberCount = (groupID) =>
    (S.managedUsers || []).filter((user) =>
        (user.groups || []).includes(groupID),
    ).length;

function renderGroupList() {
    const query = $("groupSearch").value.trim().toLocaleLowerCase("ja-JP");
    const items = groupsOfKind();
    const groups = items.filter((group) =>
        !query || group.id.toLocaleLowerCase().includes(query) ||
        group.name.toLocaleLowerCase("ja-JP").includes(query));
    const host = $("groupList");
    host.replaceChildren();
    $("groupCount").textContent = `${groups.length} / ${items.length} 件`;
    for (const group of groups) {
        const row = document.createElement("button");
        row.type = "button";
        row.className = "group-row";
        row.classList.toggle("selected", group.id === S.selectedGroupID);
        row.innerHTML = '<span><b></b><small></small></span><span class="group-row-count"></span>';
        row.querySelector("b").textContent = group.name;
        row.querySelector("small").textContent = group.id;
        row.querySelector(".group-row-count").textContent = `${groupMemberCount(group.id)} 名`;
        row.onclick = () => selectManagedGroup(group.id);
        host.append(row);
    }
    if (!groups.length) {
        const empty = document.createElement("div");
        empty.className = "group-list-empty";
        empty.textContent = query ? groupText().noMatch : groupText().empty;
        host.append(empty);
    }
}

function showGroupPane(pane) {
    $("groupEmpty").classList.toggle("hidden", pane !== "empty");
    $("groupForm").classList.toggle("hidden", pane !== "create");
    $("groupDetail").classList.toggle("hidden", pane !== "detail");
}

async function renderGroups(selectID = S.selectedGroupID) {
    const [groups] = await Promise.all([loadGroups(), listUsers()]);
    S.groupItems = groups;
    S.selectedGroupID = groupsOfKind().some((group) => group.id === selectID) ? selectID : "";
    renderGroupList();
    if (S.selectedGroupID) await selectManagedGroup(S.selectedGroupID);
    else showGroupPane(groupsOfKind().length ? "empty" : "create");
}

async function selectManagedGroup(groupID) {
    try {
        S.selectedGroupID = groupID;
        window.MinihubAdmin?.selected(groupText().pane, groupID);
        S.groupDetail = await api(`/api/groups/${encodeURIComponent(groupID)}`);
        $("groupAddPanel").classList.add("hidden");
        $("groupMemberSearch").value = "";
        $("groupCandidateSearch").value = "";
        renderGroupList();
        renderGroupDetail();
        showGroupPane("detail");
    } catch (error) { note(error.message, true); }
}

const userStatus = (user) => !user.enabled ? "無効" : user.role === "admin" ? "管理者" : "一般";
const groupName = (id) => S.groups?.get(id) || id;
// Role members carry via: "direct" and/or the assigned groups they belong to.
// Organization group members have no via and are always direct.
const directMember = (user) => !user.via || user.via.includes("direct");
const viaGroups = (via) => (via || []).filter((id) => id !== "direct");
function memberNote(user) {
    const groups = viaGroups(user.via);
    if (!groups.length) return userStatus(user);
    const through = `${groups.map((id) => `「${groupName(id)}」`).join("")}経由`;
    return `${userStatus(user)} · ${directMember(user) ? `個別付与・${through}` : through}`;
}

function renderUserChecks(hostID, users, query, kind) {
    const host = $(hostID), normalized = query.trim().toLocaleLowerCase("ja-JP");
    const filtered = users.filter((user) => !normalized ||
        user.id.toLocaleLowerCase().includes(normalized) ||
        user.name.toLocaleLowerCase("ja-JP").includes(normalized));
    host.replaceChildren();
    for (const user of filtered) {
        const label = document.createElement("label");
        label.className = "group-check-row";
        label.innerHTML = '<input class="form-check-input" type="checkbox"><span></span><small></small>';
        const input = label.querySelector("input");
        input.value = user.id;
        input.dataset.kind = kind;
        // A member who holds a role only through a group is removed by
        // unassigning the group, not here.
        input.disabled = kind === "member" && !directMember(user);
        if (input.disabled) input.title = "グループ経由のため、割り当てグループから解除してください";
        input.onchange = () => {
            if (kind === "member") $("removeGroupMembers").disabled = !selectedUserIDs("member").length;
        };
        label.querySelector("span").textContent = `${user.name} (@${user.id})`;
        label.querySelector("small").textContent = memberNote(user);
        host.append(label);
    }
    if (!filtered.length) {
        const empty = document.createElement("div");
        empty.className = "group-list-empty";
        empty.textContent = normalized ? "該当するユーザーはいません" : "対象ユーザーはいません";
        host.append(empty);
    }
}

const selectedUserIDs = (kind) => Array.from(
    document.querySelectorAll(`input[data-kind="${kind}"]:checked`),
    (input) => input.value,
);

// Channel maintenance is shared by workspace administrators and delegated channel managers.
S.managedChannels = [];
S.managedChannelDetail = null;

function renderGroupMembers() {
    const members = S.groupDetail?.members || [];
    const direct = members.filter(directMember).length;
    $("groupMemberCount").textContent = direct === members.length
        ? `${members.length} 名`
        : `${members.length} 名（個別付与 ${direct} 名）`;
    renderUserChecks("groupMembers", members, $("groupMemberSearch").value, "member");
    $("removeGroupMembers").disabled = true;
}

function renderGroupCandidates() {
    const memberIDs = new Set((S.groupDetail?.members || []).filter(directMember).map((user) => user.id));
    renderUserChecks("groupCandidates", (S.managedUsers || []).filter((user) =>
        !memberIDs.has(user.id)), $("groupCandidateSearch").value, "candidate");
}

function renderGroupDetail() {
    const detail = S.groupDetail;
    $("groupDetailTitle").textContent = detail.name;
    $("groupDetailID").textContent = `ID: ${detail.id}`;
    $("groupName").value = detail.name;
    $("changeGroupKind").textContent = groupText().changeTo;
    const role = (detail.kind || "") === "role";
    $("groupChannelsSection").classList.toggle("hidden", role);
    $("groupAppsSection").classList.toggle("hidden", !role);
    $("roleGroupsSection").classList.toggle("hidden", !role);
    $("groupRolesSection").classList.toggle("hidden", role);
    if (role) {
        renderGroupApps(detail.id);
        renderRoleGroups();
    } else renderGroupRoles();
    renderGroupMembers();
    renderGroupCandidates();
    const channels = $("groupChannels");
    channels.replaceChildren();
    for (const channel of detail.channels || []) {
        const row = document.createElement("div");
        row.className = "group-channel-row";
        row.innerHTML = "<span></span><small></small>";
        row.querySelector("span").textContent = channel.name;
        row.querySelector("small").textContent = `${channel.type === "private" ? "非公開" : "公開"} · ${channel.id}`;
        channels.append(row);
    }
    if (!channels.children.length) {
        const empty = document.createElement("div");
        empty.className = "group-list-empty";
        empty.textContent = "割り当てられたチャンネルはありません";
        channels.append(empty);
    }
}

// renderGroupApps lists the OpenID Connect clients a role lets its members
// sign in to. The list is cached until the apps pane changes it.
async function renderGroupApps(groupID) {
    const host = $("groupApps");
    if (!S.oidcClients) {
        try { S.oidcClients = await api("/api/admin/oidc-clients"); } catch { S.oidcClients = []; }
    }
    if (S.groupDetail?.id !== groupID) return;
    host.replaceChildren();
    for (const client of S.oidcClients.filter((c) => (c.allowedGroups || []).includes(groupID))) {
        const row = document.createElement("div");
        row.className = "group-channel-row";
        row.innerHTML = "<span></span><small></small>";
        row.querySelector("span").textContent = client.name;
        row.querySelector("small").textContent = client.id;
        host.append(row);
    }
    if (!host.children.length) {
        const empty = document.createElement("div");
        empty.className = "group-list-empty";
        empty.textContent = "このロールでログインを許可している連携アプリはありません";
        host.append(empty);
    }
}

const emptyRow = (host, text) => {
    const empty = document.createElement("div");
    empty.className = "group-list-empty";
    empty.textContent = text;
    host.append(empty);
};

// renderRoleGroups lists the organization groups assigned to the selected
// role and offers the remaining organization groups for assignment.
function renderRoleGroups() {
    const assigned = S.groupDetail?.assignedGroups || [];
    const host = $("roleGroups");
    host.replaceChildren();
    for (const group of assigned) {
        const label = document.createElement("label");
        label.className = "group-check-row";
        label.innerHTML = '<input class="form-check-input" type="checkbox"><span></span><small></small>';
        const input = label.querySelector("input");
        input.value = group.id;
        input.dataset.kind = "role-group";
        input.onchange = () => { $("removeRoleGroups").disabled = !selectedUserIDs("role-group").length; };
        label.querySelector("span").textContent = group.name;
        label.querySelector("small").textContent = `${group.id} · ${groupMemberCount(group.id)} 名`;
        host.append(label);
    }
    if (!assigned.length) emptyRow(host, "割り当てられたグループはありません");
    $("removeRoleGroups").disabled = true;
    const assignedIDs = new Set(assigned.map((group) => group.id));
    const select = $("roleGroupCandidate");
    select.replaceChildren();
    const candidates = S.groupItems.filter((group) => !(group.kind || "") && !assignedIDs.has(group.id));
    for (const group of candidates) select.add(new Option(`${group.name} (${group.id})`, group.id));
    if (!candidates.length) select.add(new Option("割り当てられるグループはありません", ""));
    select.disabled = $("addRoleGroup").disabled = !candidates.length;
}

// renderGroupRoles lists the roles an organization group is assigned to.
function renderGroupRoles() {
    const host = $("groupRoles");
    host.replaceChildren();
    for (const role of S.groupDetail?.roles || []) {
        const row = document.createElement("div");
        row.className = "group-channel-row";
        row.innerHTML = '<a></a><small></small>';
        const link = row.querySelector("a");
        link.href = `#roles/${encodeURIComponent(role.id)}`;
        link.textContent = role.name;
        row.querySelector("small").textContent = role.id;
        host.append(row);
    }
    if (!host.children.length) emptyRow(host, "このグループに割り当てられたアプリ権限はありません");
}

async function changeRoleGroups(add, remove) {
    S.groupDetail = await api(`/api/groups/${encodeURIComponent(S.selectedGroupID)}/groups`, {
        method: "PATCH", body: JSON.stringify({ add, remove }),
    });
    await refreshAfterGroupChange();
    renderGroupDetail();
    renderGroupList();
}
$("addRoleGroup").onclick = async () => {
    const id = $("roleGroupCandidate").value;
    if (!id) return;
    try {
        await changeRoleGroups([id], []);
        note(`グループ「${groupName(id)}」をロールに割り当てました`);
    } catch (error) { note(error.message, true); }
};
$("removeRoleGroups").onclick = async () => {
    const remove = selectedUserIDs("role-group");
    if (!remove.length) return;
    if (!window.confirm(`${remove.length} 件のグループの割り当てを解除します。\n\n個別に付与されていない所属ユーザーは、このロールを失います。`)) return;
    try {
        await changeRoleGroups([], remove);
        note(`${remove.length} 件のグループの割り当てを解除しました`);
    } catch (error) { note(error.message, true); }
};

// renderUserAccess shows, read-only, a user's organization groups, the roles
// held directly or through a group, and the apps the user may sign in to.
async function renderUserAccess(userID) {
    const host = $("userAccessBody");
    host.replaceChildren();
    host.textContent = "読み込み中…";
    let access;
    try {
        access = await api(`/api/users/${encodeURIComponent(userID)}/access`);
    } catch (error) {
        if ($("editid").value === userID) host.textContent = `読み込めませんでした: ${error.message}`;
        return;
    }
    if ($("editid").value !== userID) return;
    host.replaceChildren();
    const roleNames = new Map(access.roles.map((role) => [role.id, role.name]));
    const block = (title, items, emptyText) => {
        const heading = document.createElement("h5");
        heading.textContent = title;
        const list = document.createElement("div");
        list.className = "group-channel-list";
        for (const [name, detail] of items) {
            const row = document.createElement("div");
            row.className = "group-channel-row";
            row.innerHTML = "<span></span><small></small>";
            row.querySelector("span").textContent = name;
            row.querySelector("small").textContent = detail;
            list.append(row);
        }
        if (!items.length) emptyRow(list, emptyText);
        host.append(heading, list);
    };
    block("所属グループ", access.groups.map((group) => [group.name, group.id]), "所属グループはありません");
    block("アプリ権限", access.roles.map((role) => [role.name, role.via.map((via) =>
        via === "direct" ? "個別付与" : `「${groupName(via)}」経由`).join("・")]), "アプリ権限はありません");
    block("ログインできる連携アプリ", access.apps.map((app) => [app.name, app.everyone
        ? "全員に許可"
        : (app.via || []).map((id) => `「${roleNames.get(id) || groupName(id)}」で許可`).join("・")]), "ログインできる連携アプリはありません");
}

async function refreshAfterGroupChange() {
    S.managedUsers = await api("/api/users");
    S.me = { ...S.me, ...(await api("/api/me")) };
    await loadChannels();
    if (S.channel && !S.channels.some((channel) => channel.id === S.channel.id)) {
        S.channel = null;
        S.msgs = [];
        $("title").textContent = "チャンネルを選択";
        $("desc").textContent = "チャンネル一覧から選択してください";
        $("messages").innerHTML = '<div class="muted">メッセージはここに表示されます</div>';
        $("input").disabled = $("send").disabled = true;
    }
}

async function changeManagedGroupMembers(add, remove) {
    S.groupDetail = await api(`/api/groups/${encodeURIComponent(S.selectedGroupID)}/members`, {
        method: "PATCH", body: JSON.stringify({ add, remove }),
    });
    await refreshAfterGroupChange();
    renderGroupDetail();
    renderGroupList();
}

async function openGroups(groupID = "", kind = "") {
    if (S.groupKindFilter !== kind) {
        S.selectedGroupID = "";
        S.groupDetail = null;
    }
    S.groupKindFilter = kind;
    const text = groupText();
    $("groupModalTitle").textContent = text.title;
    $("groupPaneLead").textContent = text.lead;
    $("groupSearchLabel").textContent = `登録済み${text.noun}`;
    $("newGroup").textContent = text.create;
    $("groupFormTitle").textContent = `新しい${text.noun}`;
    document.querySelector('label[for="gid"]').firstChild.textContent = `${text.noun}ID`;
    $("groupEmpty").textContent = text.pick;
    $("deleteGroup").textContent = `${text.noun}を削除`;
    $("groupForm").reset();
    $("groupSearch").value = "";
    $("groupMemberSearch").value = "";
    $("groupCandidateSearch").value = "";
    await renderGroups(groupID || S.selectedGroupID);
}
$("groupSearch").oninput = renderGroupList;
$("groupMemberSearch").oninput = renderGroupMembers;
$("groupCandidateSearch").oninput = renderGroupCandidates;
$("newGroup").onclick = () => {
    S.selectedGroupID = "";
    S.groupDetail = null;
    $("groupForm").reset();
    renderGroupList();
    showGroupPane("create");
};
$("toggleAddMembers").onclick = () => {
    $("groupAddPanel").classList.toggle("hidden");
    renderGroupCandidates();
};
$("addGroupMembers").onclick = async () => {
    const add = selectedUserIDs("candidate");
    if (!add.length) return note("追加するユーザーを選択してください", true);
    try {
        await changeManagedGroupMembers(add, []);
        $("groupAddPanel").classList.add("hidden");
        note(`${add.length} 名を${groupText().noun}に追加しました`);
    } catch (error) { note(error.message, true); }
};
$("removeGroupMembers").onclick = async () => {
    const remove = selectedUserIDs("member");
    if (!remove.length) return;
    try {
        await changeManagedGroupMembers([], remove);
        note(`${remove.length} 名を${groupText().noun}から解除しました`);
    } catch (error) { note(error.message, true); }
};
$("groupNameForm").onsubmit = async (event) => {
    event.preventDefault();
    try {
        const group = await api(`/api/groups/${encodeURIComponent(S.selectedGroupID)}`, {
            method: "PUT", body: JSON.stringify({ name: $("groupName").value.trim() }),
        });
        S.groupDetail.name = group.name;
        await loadGroups();
        await renderGroups(group.id);
        note(`${groupText().noun}を更新しました`);
    } catch (error) { note(error.message, true); }
};
$("changeGroupKind").onclick = async () => {
    const detail = S.groupDetail;
    const toRole = S.groupKindFilter !== "role";
    const message = toRole
        ? `「${detail.name}」をロール（アプリ権限）に変更します。\n\nチャンネルの参加グループや @グループ メンションには使えなくなります。所属ユーザーはそのまま引き継ぎます。`
        : `「${detail.name}」を所属グループに変更します。\n\nチャンネルの参加グループや @グループ メンションに使えるようになります。所属ユーザーはそのまま引き継ぎます。`;
    if (!window.confirm(message)) return;
    try {
        await api(`/api/groups/${encodeURIComponent(detail.id)}`, {
            method: "PUT", body: JSON.stringify({ name: detail.name, kind: toRole ? "role" : "" }),
        });
        note(toRole ? "ロールに変更しました" : "所属グループに変更しました");
        location.hash = `#${toRole ? "roles" : "groups"}/${encodeURIComponent(detail.id)}`;
    } catch (error) { note(error.message, true); }
};
$("deleteGroup").onclick = async () => {
    const detail = S.groupDetail;
    const message = (detail.kind || "") === "role"
        ? `ロール「${detail.name}」を削除します。\n\n所属ユーザー: ${detail.members.length} 名\n\nこのロールでログインを許可していた連携アプリには、所属ユーザーがログインできなくなります。この操作は元に戻せません。`
        : `「${detail.name}」を削除します。\n\n所属ユーザー: ${detail.members.length} 名\n割当チャンネル: ${detail.channels.length} 件\n\n所属とチャンネル割当も解除されます。この操作は元に戻せません。`;
    if (!window.confirm(message)) return;
    try {
        await api(`/api/groups/${encodeURIComponent(detail.id)}`, { method: "DELETE" });
        S.selectedGroupID = "";
        S.groupDetail = null;
        await refreshAfterGroupChange();
        await renderGroups();
        note(`${groupText().noun}を削除しました`);
    } catch (error) { note(error.message, true); }
};
$("groupForm").onsubmit = async (event) => {
    event.preventDefault();
    try {
        const id = $("gid").value.trim();
        await api("/api/groups", {
            method: "POST",
            body: JSON.stringify({
                id: $("gid").value.trim(),
                name: $("gname").value.trim(),
                kind: S.groupKindFilter,
            }),
        });
        event.target.reset();
        await renderGroups(id);
        note(`${groupText().noun}を登録しました`);
    } catch (error) {
        note(error.message, true);
    }
};

function renderAIGroupCheckboxes(selectedGroupIDs = []) {
    const host = $("aiGroupsList");
    host.replaceChildren();
    const selectedSet = new Set(selectedGroupIDs || []);
    const groups = Array.from(S.groups.entries()).map(([id, name]) => ({ id, name }));
    for (const group of groups) {
        const label = document.createElement("label");
        label.className = "group-check-row";
        label.innerHTML = '<input class="form-check-input" type="checkbox"><span></span><small></small>';
        const input = label.querySelector("input");
        input.value = group.id;
        input.checked = selectedSet.has(group.id);
        label.querySelector("span").textContent = group.name;
        label.querySelector("small").textContent = S.groupKinds?.get(group.id) === "role" ? `${group.id} · ロール` : group.id;
        host.append(label);
    }
    if (!groups.length) {
        const empty = document.createElement("div");
        empty.className = "group-list-empty";
        empty.textContent = "登録されているグループはありません";
        host.append(empty);
    }
}

function getSelectedAIGroupIDs() {
    return Array.from(
        document.querySelectorAll("#aiGroupsList input[type='checkbox']:checked"),
        (input) => input.value,
    );
}

function showAIPane(mode, account = null) {
    $("aiEmpty").classList.toggle("hidden", mode !== "empty");
    $("aiForm").classList.toggle("hidden", mode === "empty");
    if (mode === "create") {
        $("aiDetailTitle").textContent = "新規AI登録";
        $("aiDetailID").textContent = "";
        $("deleteAI").classList.add("hidden");
        $("aiIDRequiredBadge")?.classList.remove("hidden");
        $("aiID").disabled = false;
        $("aiID").value = "";
        syncAIIDField();
        $("aiName").value = "";
        $("aiEnabled").checked = true;
        $("aiURL").value = "";
        $("aiModel").value = "";
        $("aiTimeout").value = "";
        $("aiToken").value = "";
        $("aiToken").placeholder = "トークンを入力";
        $("aiTokenStatus").textContent = "";
        $("aiTokenEnv").value = "";
        $("aiSystemPrompt").value = "";
        $("aiTemperature").value = "";
        $("aiTopP").value = "";
        $("aiMaxTokens").value = "";
        renderAIGroupCheckboxes([]);
    } else if (mode === "edit" && account) {
        $("aiDetailTitle").textContent = account.name || "AI設定";
        $("aiDetailID").textContent = `ID: ${account.id}`;
        $("deleteAI").classList.remove("hidden");
        $("aiIDRequiredBadge")?.classList.add("hidden");
        $("aiID").disabled = true;
        $("aiID").value = account.id;
        syncAIIDField();
        $("aiName").value = account.name || "";
        $("aiEnabled").checked = account.enabled !== false;
        $("aiURL").value = account.url || "";
        $("aiModel").value = account.model || "";
        $("aiTimeout").value = account.timeout || "";
        $("aiToken").value = "";
        $("aiToken").placeholder = account.tokenConfigured ? "設定済み（変更する場合のみ入力）" : "未設定（変更する場合に入力）";
        $("aiTokenStatus").textContent = account.tokenConfigured ? "※APIトークンが設定されています。変更しない場合は空欄のままにしてください。" : "";
        $("aiTokenEnv").value = account.tokenEnv || "";
        $("aiSystemPrompt").value = account.systemPrompt || "";
        $("aiTemperature").value = account.temperature != null ? account.temperature : "";
        $("aiTopP").value = account.topP != null ? account.topP : "";
        $("aiMaxTokens").value = account.maxTokens != null ? account.maxTokens : "";
        renderAIGroupCheckboxes(account.groups || []);
    }
}

function renderAIList() {
    const query = $("aiSearch").value.trim().toLocaleLowerCase("ja-JP");
    const accounts = (S.managedAIAccounts || []).filter((a) =>
        !query || a.id.toLocaleLowerCase().includes(query) ||
        (a.name || "").toLocaleLowerCase("ja-JP").includes(query),
    );
    const host = $("aiList");
    host.replaceChildren();
    $("aiCount").textContent = `${accounts.length} / ${(S.managedAIAccounts || []).length} 件`;
    for (const a of accounts) {
        const row = document.createElement("button");
        row.type = "button";
        row.className = "group-row";
        row.classList.toggle("selected", a.id === S.selectedAIID);
        row.innerHTML = '<span><b></b><small></small></span><span class="group-row-count"></span>';
        row.querySelector("b").textContent = a.name;
        row.querySelector("small").textContent = a.id;
        row.querySelector(".group-row-count").textContent = !a.enabled ? "無効" : a.groups?.length ? `${a.groups.length} グループ` : "全ユーザー";
        row.onclick = () => selectManagedAI(a.id);
        host.append(row);
    }
    if (!accounts.length) {
        const empty = document.createElement("div");
        empty.className = "group-list-empty";
        empty.textContent = query ? "該当するAIはありません" : "AIが登録されていません";
        host.append(empty);
    }
}

async function selectManagedAI(id) {
    S.selectedAIID = id;
    window.MinihubAdmin?.selected("ai", id);
    renderAIList();
    try {
        const account = await api(`/api/admin/ai-accounts/${encodeURIComponent(id)}`);
        showAIPane("edit", account);
    } catch (error) {
        note(`AI設定を取得できません: ${error.message}`, true);
    }
}

async function loadManagedAIAccounts(selectID = S.selectedAIID) {
    await loadGroups();
    try {
        S.managedAIAccounts = await api("/api/admin/ai-accounts");
    } catch (error) {
        note(`AI一覧を取得できません: ${error.message}`, true);
        S.managedAIAccounts = [];
    }
    S.selectedAIID = S.managedAIAccounts.some((a) => a.id === selectID) ? selectID : "";
    renderAIList();
    if (S.selectedAIID) {
        await selectManagedAI(S.selectedAIID);
    } else {
        showAIPane(S.managedAIAccounts.length ? "empty" : "create");
    }
}

async function openAI(id = "") {
    $("aiSearch").value = "";
    await loadManagedAIAccounts(id || S.selectedAIID);
}
$("aiSearch").oninput = renderAIList;
$("newAI").onclick = () => {
    S.selectedAIID = "";
    renderAIList();
    showAIPane("create");
    $("aiID").focus();
};
$("deleteAI").onclick = async () => {
    if (!S.selectedAIID) return;
    const account = S.managedAIAccounts?.find((a) => a.id === S.selectedAIID);
    const name = account ? account.name : S.selectedAIID;
    if (!window.confirm(`「${name}」を削除しますか？\n\nこの操作は元に戻せません。`)) return;
    try {
        await api(`/api/admin/ai-accounts/${encodeURIComponent(S.selectedAIID)}`, { method: "DELETE" });
        S.selectedAIID = "";
        note("AIを削除しました");
        await reloadAIAccounts();
        await loadManagedAIAccounts();
    } catch (error) {
        note(error.message, true);
    }
};
$("aiForm").onsubmit = async (event) => {
    event.preventDefault();
    const token = $("aiToken").value;
    const tokenEnv = $("aiTokenEnv").value.trim();
    if (token && tokenEnv) {
        return note("APIトークンと環境変数名はどちらか一方のみ指定してください", true);
    }
    const tempVal = $("aiTemperature").value.trim();
    const topPVal = $("aiTopP").value.trim();
    const maxTokensVal = $("aiMaxTokens").value.trim();
    const temperature = tempVal === "" ? null : Number(tempVal);
    const topP = topPVal === "" ? null : Number(topPVal);
    const maxTokens = maxTokensVal === "" ? null : parseInt(maxTokensVal, 10);

    const payload = {
        name: $("aiName").value.trim(),
        enabled: $("aiEnabled").checked,
        url: $("aiURL").value.trim(),
        model: $("aiModel").value.trim(),
        timeout: $("aiTimeout").value.trim(),
        token,
        tokenEnv,
        groups: getSelectedAIGroupIDs(),
        systemPrompt: $("aiSystemPrompt").value,
        temperature,
        topP,
        maxTokens,
    };

    if (S.selectedAIID) {
        try {
            await api(`/api/admin/ai-accounts/${encodeURIComponent(S.selectedAIID)}`, {
                method: "PUT",
                body: JSON.stringify(payload),
            });
            note("AI設定を保存しました");
            await reloadAIAccounts();
            await loadManagedAIAccounts(S.selectedAIID);
        } catch (error) {
            note(error.message, true);
        }
    } else {
        const id = $("aiID").value.trim();
        payload.id = id;
        try {
            await api("/api/admin/ai-accounts", {
                method: "POST",
                body: JSON.stringify(payload),
            });
            note("AIを登録しました");
            await reloadAIAccounts();
            await loadManagedAIAccounts(id);
        } catch (error) {
            note(error.message, true);
        }
    }
};

// --- User Management ---
const split = (x) =>
    x
        .split(",")
        .map((y) => y.trim())
        .filter(Boolean);

function renderUserGroups(groupIDs) {
    const selected = new Set(groupIDs || []);
    for (const option of [...$("editgroups").options, ...$("editroles").options]) option.selected = selected.has(option.value);
}
// selectedUserGroups joins a user form's two selects: groups and roles.
const selectedUserGroups = (prefix) => [...selectedGroups(`${prefix}groups`), ...selectedGroups(`${prefix}roles`)];

function editUser(u, row) {
    window.MinihubAdmin?.selected("users", u.id);
    document
        .querySelectorAll("#userList .user")
        .forEach((x) => x.classList.toggle("selected", x === row));
    $("editid").value = u.id;
    $("editname").value = u.name;
    $("editemail").value = u.email || "";
    $("editpw").value = "";
    $("editrole").value = u.role;
    S.editingUserGroups = [...(u.groups || [])];
    renderUserGroups(u.groups);
    $("editenabled").checked = u.enabled;
    renderUserAccess(u.id);
    $("one").classList.add("hidden");
    $("bulk").classList.add("hidden");
    $("editUser").classList.remove("hidden");
}

async function createUsers(users, form) {
    try {
        let r = await api("/api/users", {
            method: "POST",
            body: JSON.stringify({ users }),
        });
        form.reset();
        await listUsers();
        S.directory.clear();
        note(r.length + "名を登録しました");
    } catch (x) {
        note(x.message, true);
    }
}
$("one").onsubmit = (e) => {
    e.preventDefault();
    createUsers(
        [
            {
                id: $("newid").value.trim(),
                name: $("newname").value.trim(),
                email: $("newemail").value.trim(),
                password: $("newpw").value,
                role: $("newrole").value,
                groups: selectedUserGroups("new"),
            },
        ],
        e.target,
    );
};
$("bulk").onsubmit = (e) => {
    e.preventDefault();
    try {
        let users = $("bulktext")
            .value.split(/\r?\n/)
            .map((x) => x.trim())
            .filter((x) => x && !x.startsWith("#"))
            .map((x, i) => {
                let p = x.split("\t");
                if (p.length < 3)
                    throw Error(`${i + 1}行目は3列以上必要です`);
                const problem = MinihubIDs.idProblem(p[0], userIDRules);
                if (problem) throw Error(`${i + 1}行目: ${problem}`);
                return {
                    id: p[0],
                    name: p[1],
                    password: p[2],
                    role: p[3] || "user",
                    groups: split(p[4] || ""),
                    email: (p[5] || "").trim(),
                };
            });
        createUsers(users, e.target);
    } catch (x) {
        note(x.message, true);
    }
};
$("editUser").onsubmit = async (e) => {
    e.preventDefault();
    try {
        let id = $("editid").value,
            updated = await api(
                "/api/users/" + encodeURIComponent(id),
                {
                    method: "PUT",
                    body: JSON.stringify({
                        name: $("editname").value.trim(),
                        email: $("editemail").value.trim(),
                        password: $("editpw").value,
                        role: $("editrole").value,
                        enabled: $("editenabled").checked,
                    }),
                },
            );
        const groups = idDelta(S.editingUserGroups, new Set(selectedUserGroups("edit")));
        for (const groupID of groups.add)
            await api(`/api/groups/${encodeURIComponent(groupID)}/members`, { method: "PATCH", body: { add: [id], remove: [] } });
        for (const groupID of groups.remove)
            await api(`/api/groups/${encodeURIComponent(groupID)}/members`, { method: "PATCH", body: { add: [], remove: [id] } });
        if (groups.add.length || groups.remove.length) updated.groups = selectedUserGroups("edit");
        await listUsers();
        S.directory.clear();
        if (updated.id === S.me.id) {
            S.me.name = updated.name;
            S.me.role = updated.role;
            S.me.groups = updated.groups || [];
            if (updated.role !== "admin") location.replace(Minihub.url("/"));
        }
        note("ユーザー設定を変更しました");
        $("editUser").classList.add("hidden");
        $("one").classList.remove("hidden");
    } catch (x) {
        note(x.message, true);
    }
};

// Scalable user management: searchable list and an independently scrolling editor.
S.managedUsers = [];
function renderManagedUsers() {
    const query = $("userSearch")
        .value.trim()
        .toLocaleLowerCase("ja-JP");
    const users = S.managedUsers.filter(
        (user) =>
            !query ||
            user.id.toLocaleLowerCase().includes(query) ||
            user.name.toLocaleLowerCase("ja-JP").includes(query),
    );
    const host = $("userList");
    host.replaceChildren();
    $("userCount").textContent =
        `${users.length} / ${S.managedUsers.length} 名`;
    for (const user of users) {
        const row = document.createElement("button");
        row.type = "button";
        row.className = "user";
        row.dataset.userId = user.id;
        row.innerHTML =
            '<span class="user-avatar"></span><span class="user-copy"><b></b><small></small></span><span class="user-role"></span>';
        row.querySelector(".user-avatar").textContent = ini(
            user.name,
        );
        row.querySelector("b").textContent = user.name;
        row.querySelector("small").textContent = "@" + user.id;
        const role = row.querySelector(".user-role");
        role.textContent = user.enabled
            ? user.role === "admin"
                ? "管理者"
                : "一般"
            : "無効";
        role.classList.toggle(
            "admin",
            user.enabled && user.role === "admin",
        );
        role.classList.toggle("disabled", !user.enabled);
        row.onclick = () => {
            document
                .querySelectorAll(".tabs .btn")
                .forEach((button) =>
                    button.classList.remove("active"),
                );
            editUser(user, row);
        };
        host.append(row);
    }
    if (!users.length) {
        const empty = document.createElement("div");
        empty.className = "user-empty";
        empty.textContent = query
            ? "該当するユーザーはいません"
            : "ユーザーが登録されていません";
        host.append(empty);
    }
}
async function listUsers() {
    S.managedUsers = await api("/api/users");
    renderManagedUsers();
    return S.managedUsers;
}
$("userSearch").oninput = renderManagedUsers;
async function openUsers(userID = "") {
    $("userSearch").value = "";
    await listUsers();
    $("editUser").classList.add("hidden");
    $("bulk").classList.add("hidden");
    $("one").classList.remove("hidden");
    document
        .querySelectorAll(".tabs .btn")
        .forEach((button) =>
            button.classList.toggle(
                "active",
                button.dataset.tab === "one",
            ),
        );
    const user = userID && S.managedUsers.find((item) => item.id === userID);
    if (user) editUser(user, document.querySelector(`#userList .user[data-user-id="${CSS.escape(user.id)}"]`));
}
document.querySelectorAll("[data-tab]").forEach(
    (button) =>
        (button.onclick = () => {
            $("one").classList.toggle(
                "hidden",
                button.dataset.tab !== "one",
            );
            $("bulk").classList.toggle(
                "hidden",
                button.dataset.tab !== "bulk",
            );
            $("editUser").classList.add("hidden");
            document
                .querySelectorAll("#userList .user")
                .forEach((row) => row.classList.remove("selected"));
            document
                .querySelectorAll(".tabs .btn")
                .forEach((tab) =>
                    tab.classList.toggle("active", tab === button),
                );
        }),
);

// Entry points for the admin page router (admin-page.js).
window.MinihubAdminViews = { openUsers, openGroups, openAI };

// --- Webhooks Management ---
S.managedWebhooks = [];
S.selectedWebhookID = "";

function populateWebhookChannels(selectedChannelID = "") {
    const select = $("webhookChannel");
    if (!select) return;
    select.innerHTML = "";
    const channels = S.channels || [];
    channels.forEach((ch) => {
        if (ch.archivedAt) return;
        const opt = document.createElement("option");
        opt.value = ch.id;
        opt.textContent = `${ch.name} (${ch.type === "private" ? "非公開" : "公開"})`;
        if (ch.id === selectedChannelID) opt.selected = true;
        select.appendChild(opt);
    });
}

function showWebhookPane(pane) {
    $("webhookEmpty")?.classList.toggle("hidden", pane !== "empty");
    $("webhookForm")?.classList.toggle("hidden", pane !== "form");
    $("webhookCreatedNotice")?.classList.toggle("hidden", pane !== "notice");
}

function renderWebhookList() {
    const query = ($("webhookSearch")?.value || "").trim().toLocaleLowerCase("ja-JP");
    const items = (S.managedWebhooks || []).filter((w) =>
        !query || `${w.name} ${w.id} ${w.channelId}`.toLocaleLowerCase("ja-JP").includes(query)
    );
    $("webhookCount").textContent = `${items.length}件`;
    const host = $("webhookList");
    host.replaceChildren();

    for (const wh of items) {
        const row = document.createElement("button");
        row.type = "button";
        row.className = "group-row";
        row.classList.toggle("selected", wh.id === S.selectedWebhookID);

        const ch = S.channels?.find((c) => c.id === wh.channelId);
        const chName = ch ? ch.name : wh.channelId;

        row.innerHTML = '<span><b></b><small></small></span><span class="badge"></span>';
        row.querySelector("b").textContent = `📢 ${wh.name}`;
        row.querySelector("small").textContent = `#${chName} (${wh.id})`;

        const badge = row.querySelector(".badge");
        badge.className = wh.enabled ? "badge badge-success" : "badge badge-secondary";
        badge.textContent = wh.enabled ? "有効" : "無効";

        row.onclick = () => selectManagedWebhook(wh.id);
        host.append(row);
    }

    if (!items.length) {
        const empty = document.createElement("div");
        empty.className = "user-empty";
        empty.textContent = query ? "該当するWebhookはありません" : "Webhookが登録されていません";
        host.appendChild(empty);
    }
}

async function loadManagedWebhooks(selectID = "") {
    try {
        S.managedWebhooks = await api("/api/admin/webhooks");
    } catch (err) {
        note(`Webhook一覧を取得できません: ${err.message}`, true);
        S.managedWebhooks = [];
    }
    S.selectedWebhookID = S.managedWebhooks.some((w) => w.id === selectID) ? selectID : "";
    renderWebhookList();
    if (S.selectedWebhookID) {
        selectManagedWebhook(S.selectedWebhookID);
    } else {
        showWebhookPane(S.managedWebhooks.length ? "empty" : "form");
        if (!S.managedWebhooks.length) setupNewWebhookForm();
    }
}

function setupNewWebhookForm() {
    S.selectedWebhookID = "";
    renderWebhookList();
    showWebhookPane("form");
    $("webhookDetailTitle").textContent = "Webhook新規登録";
    $("webhookDetailID").textContent = "IDは登録時に自動生成されます";
    $("deleteWebhook").classList.add("hidden");
    $("webhookMetaFields").classList.add("hidden");
    $("webhookName").value = "";
    $("webhookDescription").value = "";
    $("webhookEnabled").checked = true;
    populateWebhookChannels(S.channel?.id || (S.channels && S.channels[0]?.id) || "");
    $("webhookName").focus();
}

function selectManagedWebhook(id) {
    const wh = S.managedWebhooks.find((w) => w.id === id);
    if (!wh) return;
    S.selectedWebhookID = id;
    window.MinihubAdmin?.selected("webhooks", id);
    renderWebhookList();
    showWebhookPane("form");
    $("webhookDetailTitle").textContent = "Webhook設定";
    $("webhookDetailID").textContent = wh.id;
    $("deleteWebhook").classList.remove("hidden");
    $("webhookMetaFields").classList.remove("hidden");
    $("webhookName").value = wh.name;
    $("webhookDescription").value = wh.description || "";
    $("webhookEnabled").checked = wh.enabled;
    $("webhookLastUsed").textContent = wh.lastUsedAt ? new Date(wh.lastUsedAt).toLocaleString("ja-JP") : "未利用";
    populateWebhookChannels(wh.channelId);
}

function displayCreatedWebhookNotice(webhookID, rawToken) {
    const origin = window.location.origin;
    const basePath = (typeof Minihub !== "undefined" && Minihub.basePath) || (typeof S !== "undefined" && S.basePath) || "";
    const url = `${origin}${basePath}/api/webhooks/${webhookID}/${rawToken}`;
    const curlCmd = `curl -X POST -H "Content-Type: application/json" -d '{"text": "外部システムからのテスト通知です"}' "${url}"`;
    const psCmd = `Invoke-RestMethod -Uri "${url}" -Method Post -ContentType "application/json" -Body '{"text": "外部システムからのテスト通知です"}'`;

    $("createdWebhookURL").value = url;
    $("createdWebhookCurl").value = curlCmd;
    $("createdWebhookPowershell").value = psCmd;

    showWebhookPane("notice");
}

async function openWebhooks(id = "") {
    $("webhookSearch").value = "";
    await loadManagedWebhooks(id);
}
$("webhookSearch").oninput = renderWebhookList;
$("newWebhook").onclick = setupNewWebhookForm;
$("dismissWebhookNotice").onclick = () => {
    if (S.selectedWebhookID) {
        selectManagedWebhook(S.selectedWebhookID);
    } else {
        showWebhookPane(S.managedWebhooks.length ? "empty" : "form");
    }
};

$("copyWebhookURL").onclick = async () => {
    try {
        await navigator.clipboard.writeText($("createdWebhookURL").value);
        note("Webhook URLをコピーしました");
    } catch {
        note("クリップボードへのコピーに失敗しました", true);
    }
};
$("copyWebhookCurl").onclick = async () => {
    try {
        await navigator.clipboard.writeText($("createdWebhookCurl").value);
        note("cURLコマンドをコピーしました");
    } catch {
        note("クリップボードへのコピーに失敗しました", true);
    }
};
$("copyWebhookPowershell").onclick = async () => {
    try {
        await navigator.clipboard.writeText($("createdWebhookPowershell").value);
        note("PowerShellコマンドをコピーしました");
    } catch {
        note("クリップボードへのコピーに失敗しました", true);
    }
};

$("webhookForm").onsubmit = async (e) => {
    e.preventDefault();
    const isNew = !S.selectedWebhookID;
    const body = {
        name: $("webhookName").value.trim(),
        channelId: $("webhookChannel").value,
        description: $("webhookDescription").value.trim(),
        enabled: $("webhookEnabled").checked,
    };
    try {
        if (isNew) {
            const res = await api("/api/admin/webhooks", {
                method: "POST",
                body: JSON.stringify(body),
            });
            note("Webhookを作成しました");
            await loadManagedWebhooks(res.webhook.id);
            displayCreatedWebhookNotice(res.webhook.id, res.token);
        } else {
            const updated = await api(`/api/admin/webhooks/${encodeURIComponent(S.selectedWebhookID)}`, {
                method: "PUT",
                body: JSON.stringify(body),
            });
            note("Webhookを更新しました");
            await loadManagedWebhooks(updated.id);
        }
    } catch (err) {
        note(`保存に失敗しました: ${err.message}`, true);
    }
};

$("regenerateWebhookToken").onclick = async () => {
    if (!S.selectedWebhookID) return;
    const wh = S.managedWebhooks.find((w) => w.id === S.selectedWebhookID);
    const name = wh ? wh.name : S.selectedWebhookID;
    if (!window.confirm(`「${name}」のトークンを再生成しますか？\n\n※ 旧トークンは即時失効し、旧URLからの投稿はできなくなります。`)) {
        return;
    }
    try {
        const res = await api(`/api/admin/webhooks/${encodeURIComponent(S.selectedWebhookID)}/regenerate`, {
            method: "POST",
        });
        note("トークンを再生成しました");
        displayCreatedWebhookNotice(res.webhook.id, res.token);
    } catch (err) {
        note(`トークン再生成に失敗しました: ${err.message}`, true);
    }
};

$("deleteWebhook").onclick = async () => {
    if (!S.selectedWebhookID) return;
    const wh = S.managedWebhooks.find((w) => w.id === S.selectedWebhookID);
    const name = wh ? wh.name : S.selectedWebhookID;
    if (!window.confirm(`「${name}」を削除しますか？\n\nこの操作は元に戻せません。`)) {
        return;
    }
    try {
        await api(`/api/admin/webhooks/${encodeURIComponent(S.selectedWebhookID)}`, {
            method: "DELETE",
        });
        S.selectedWebhookID = "";
        note("Webhookを削除しました");
        await loadManagedWebhooks();
    } catch (err) {
        note(`削除に失敗しました: ${err.message}`, true);
    }
};


window.MinihubAdminViews.openWebhooks = openWebhooks;

// --- OpenID Connect client applications ---
// Registered applications are stored in minihub and take effect when saved.
// The client secret is shown once, right after creating or regenerating it.
S.managedApps = [];
S.selectedAppID = "";
MinihubIDs.bindIDField($("appID"));

function appNoticeVisible() {
    return !$("appSecretNotice").classList.contains("hidden");
}

function showAppPane(pane) {
    $("appEmpty").classList.toggle("hidden", pane !== "empty");
    $("appForm").classList.toggle("hidden", pane !== "form");
    $("appSecretNotice").classList.toggle("hidden", pane !== "notice");
}

const appLines = (id) => $(id).value.split("\n").map((line) => line.trim()).filter(Boolean);

function renderAppList() {
    const query = $("appSearch").value.trim().toLocaleLowerCase("ja-JP");
    const items = S.managedApps.filter((app) =>
        !query || `${app.name} ${app.id}`.toLocaleLowerCase("ja-JP").includes(query));
    $("appCount").textContent = `${items.length}件`;
    const host = $("appList");
    host.replaceChildren();
    for (const app of items) {
        const row = document.createElement("button");
        row.type = "button";
        row.className = "group-row";
        row.classList.toggle("selected", app.id === S.selectedAppID);
        row.innerHTML = '<span><b></b><small></small></span><span class="badge"></span>';
        row.querySelector("b").textContent = app.name;
        row.querySelector("small").textContent = app.id;
        const badge = row.querySelector(".badge");
        badge.className = app.enabled ? "badge badge-success" : "badge badge-secondary";
        badge.textContent = app.enabled ? "有効" : "無効";
        row.onclick = () => selectApp(app.id);
        host.append(row);
    }
    if (!items.length) {
        const empty = document.createElement("div");
        empty.className = "group-list-empty";
        empty.textContent = query ? "該当するアプリはありません" : "連携アプリは登録されていません";
        host.append(empty);
    }
}

// populateAppGroups lists roles first, then organization groups. A group
// that was deleted after it was allowed stays listed so it can be removed.
function populateAppGroups(selected = []) {
    const select = $("appGroups");
    const chosen = new Set(selected);
    const option = (id, name) => {
        const o = document.createElement("option");
        o.value = id;
        o.textContent = name ? `${name} (${id})` : `${id}（削除済み）`;
        o.selected = chosen.has(id);
        return o;
    };
    const groups = Array.from(S.groups, ([id, name]) => ({ id, name, kind: S.groupKinds?.get(id) || "" }));
    const sections = [["ロール", groups.filter((g) => g.kind === "role")], ["グループ", groups.filter((g) => g.kind !== "role")]];
    select.replaceChildren();
    for (const [label, list] of sections) {
        if (!list.length) continue;
        const optgroup = document.createElement("optgroup");
        optgroup.label = label;
        optgroup.append(...list.map((g) => option(g.id, g.name)));
        select.append(optgroup);
    }
    const missing = selected.filter((id) => !S.groups.has(id));
    if (missing.length) {
        const optgroup = document.createElement("optgroup");
        optgroup.label = "見つからないグループ";
        optgroup.append(...missing.map((id) => option(id, "")));
        select.append(optgroup);
    }
}

function fillAppForm(app) {
    $("appName").value = app?.name || "";
    $("appDescription").value = app?.description || "";
    $("appRedirects").value = (app?.redirectUris || []).join("\n");
    $("appLogoutRedirects").value = (app?.postLogoutRedirectUris || []).join("\n");
    $("appLaunchURL").value = app?.launchUrl || "";
    $("appEnabled").checked = app ? app.enabled : true;
    populateAppGroups(app?.allowedGroups || []);
}

function setupNewAppForm() {
    S.selectedAppID = "";
    renderAppList();
    showAppPane("form");
    $("appDetailTitle").textContent = "連携アプリの新規登録";
    $("appDetailID").textContent = "クライアントシークレットは登録時に発行します";
    $("appIDField").classList.remove("hidden");
    $("appID").value = "";
    $("appID").required = true;
    $("deleteApp").classList.add("hidden");
    $("appMetaFields").classList.add("hidden");
    fillAppForm(null);
    $("appID").focus();
}

function selectApp(id) {
    const app = S.managedApps.find((a) => a.id === id);
    if (!app) return;
    S.selectedAppID = id;
    window.MinihubAdmin?.selected("apps", id);
    renderAppList();
    showAppPane("form");
    $("appDetailTitle").textContent = "連携アプリ設定";
    $("appDetailID").textContent = `クライアントID: ${app.id}`;
    $("appIDField").classList.add("hidden");
    $("appID").required = false;
    $("deleteApp").classList.remove("hidden");
    $("appMetaFields").classList.remove("hidden");
    $("appUpdatedAt").textContent = app.updatedAt ? new Date(app.updatedAt).toLocaleString("ja-JP") : "—";
    fillAppForm(app);
}

function showAppSecret(app, secret) {
    $("createdAppID").value = app.id;
    $("createdAppSecret").value = secret;
    $("createdAppDiscovery").value = `${location.origin}${Minihub.basePath || ""}/.well-known/openid-configuration`;
    showAppPane("notice");
}

async function loadApps(selectID = "") {
    try {
        S.managedApps = await api("/api/admin/oidc-clients");
    } catch (err) {
        note(`連携アプリの一覧を取得できません: ${err.message}`, true);
        S.managedApps = [];
    }
    // Role views list the apps a role allows; let them fetch again.
    S.oidcClients = null;
    S.selectedAppID = S.managedApps.some((a) => a.id === selectID) ? selectID : "";
    renderAppList();
    if (S.selectedAppID) selectApp(S.selectedAppID);
    else if (S.managedApps.length) showAppPane("empty");
    else setupNewAppForm();
}

async function openApps(id = "") {
    const enabled = !!S.me?.capabilities?.oidcProvider;
    $("appsDisabled").classList.toggle("hidden", enabled);
    $("appsBrowser").classList.toggle("hidden", !enabled);
    $("appsDetail").classList.toggle("hidden", !enabled);
    if (!enabled) return;
    $("appSearch").value = "";
    await loadApps(id);
}

async function copyField(id, label) {
    try {
        await navigator.clipboard.writeText($(id).value);
        note(`${label}をコピーしました`);
    } catch {
        note("クリップボードへのコピーに失敗しました", true);
    }
}

$("appSearch").oninput = renderAppList;
$("newApp").onclick = setupNewAppForm;
$("copyAppID").onclick = () => copyField("createdAppID", "クライアントID");
$("copyAppSecret").onclick = () => copyField("createdAppSecret", "クライアントシークレット");
$("copyAppDiscovery").onclick = () => copyField("createdAppDiscovery", "ディスカバリーURL");
$("dismissAppNotice").onclick = () => {
    $("createdAppSecret").value = "";
    if (S.selectedAppID) selectApp(S.selectedAppID);
    else showAppPane(S.managedApps.length ? "empty" : "form");
};

$("appForm").onsubmit = async (e) => {
    e.preventDefault();
    const submit = $("saveAppSubmit");
    if (submit.disabled) return;
    const isNew = !S.selectedAppID;
    const body = {
        name: $("appName").value.trim(),
        description: $("appDescription").value.trim(),
        redirectUris: appLines("appRedirects"),
        postLogoutRedirectUris: appLines("appLogoutRedirects"),
        launchUrl: $("appLaunchURL").value.trim(),
        allowedGroups: Array.from($("appGroups").selectedOptions, (o) => o.value),
        enabled: $("appEnabled").checked,
    };
    if (isNew) body.id = $("appID").value.trim();
    submit.disabled = true;
    try {
        if (isNew) {
            const res = await api("/api/admin/oidc-clients", { method: "POST", body: JSON.stringify(body) });
            note("連携アプリを登録しました");
            await loadApps(res.client.id);
            showAppSecret(res.client, res.secret);
        } else {
            const updated = await api(`/api/admin/oidc-clients/${encodeURIComponent(S.selectedAppID)}`, { method: "PUT", body: JSON.stringify(body) });
            note("連携アプリの設定を保存しました");
            await loadApps(updated.id);
        }
    } catch (err) {
        note(`保存に失敗しました: ${err.message}`, true);
    } finally {
        submit.disabled = false;
    }
};

$("regenerateAppSecret").onclick = async () => {
    const app = S.managedApps.find((a) => a.id === S.selectedAppID);
    if (!app) return;
    if (!window.confirm(`「${app.name}」のクライアントシークレットを再発行しますか？\n\n※ 旧シークレットは即時失効します。連携アプリ側の設定を新しいシークレットに更新するまで、ログインできなくなります。`)) return;
    try {
        const res = await api(`/api/admin/oidc-clients/${encodeURIComponent(app.id)}/regenerate-secret`, { method: "POST" });
        note("クライアントシークレットを再発行しました");
        await loadApps(res.client.id);
        showAppSecret(res.client, res.secret);
    } catch (err) {
        note(`再発行に失敗しました: ${err.message}`, true);
    }
};

$("deleteApp").onclick = async () => {
    const app = S.managedApps.find((a) => a.id === S.selectedAppID);
    if (!app) return;
    if (!window.confirm(`「${app.name}」を削除しますか？\n\nこのアプリにはすぐにログインできなくなります。この操作は元に戻せません。一時的に止める場合は「ログインを有効にする」を外して保存してください。`)) return;
    try {
        await api(`/api/admin/oidc-clients/${encodeURIComponent(app.id)}`, { method: "DELETE" });
        S.selectedAppID = "";
        window.MinihubAdmin?.selected("apps", "");
        note("連携アプリを削除しました");
        await loadApps();
    } catch (err) {
        note(`削除に失敗しました: ${err.message}`, true);
    }
};

window.MinihubAdminViews.openApps = openApps;
