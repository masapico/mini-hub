// Channel management: settings, members, groups and managers of a channel.
// Shared by the chat page (channel managers open it in a modal from the
// channel information panel) and the admin page (shown as a pane).

async function loadManagedChannels(preferredID = "") {
    const includeArchived = S.me.role === "admin" && $("showArchivedChannels").checked;
    S.managedChannels = await api(`/api/channels?management=true${includeArchived ? "&includeArchived=true" : ""}`);
    const list = $("managedChannelList");
    list.replaceChildren();
    for (const channel of S.managedChannels) {
        const row = document.createElement("button");
        row.type = "button";
        row.className = "managed-channel-row";
        row.dataset.channelId = channel.id;
        row.innerHTML = "<b></b><small></small>";
        row.querySelector("b").textContent = channel.name;
        row.querySelector("small").textContent = `${channel.type === "private" ? "非公開" : "公開"} · ${channel.id}${channel.archivedAt ? " · アーカイブ済み" : ""}`;
        row.onclick = () => {
            if (confirmMembershipDiscard()) loadChannelManagement(channel.id).catch((error) => note(error.message, true));
        };
        list.append(row);
    }
    if (!S.managedChannels.length) {
        const empty = document.createElement("div");
        empty.className = "group-empty";
        empty.textContent = "管理できるチャンネルはありません。";
        list.append(empty);
    }
    const target = preferredID && S.managedChannels.some((item) => item.id === preferredID)
        ? preferredID : S.managedChannels[0]?.id;
    if (target) await loadChannelManagement(target);
    else {
        S.managedChannelDetail = null;
        membershipEditor = null;
        $("channelManagementEmpty").classList.remove("hidden");
        $("channelManagementDetail").classList.add("hidden");
    }
}

const membershipLabels = { members: "個別参加メンバー", groups: "参加グループ", managers: "チャンネル管理者" };
let membershipEditor = null;
let membershipBusy = false;
let managementRequest = 0;

function resetMembershipEditor() {
    const detail = S.managedChannelDetail;
    membershipEditor = {
        draft: Object.fromEntries(Object.keys(membershipLabels).map((kind) => [kind, new Set(detail[kind] || [])])),
        tab: "members", adding: false, candidates: new Set(), query: "", sort: "name",
    };
    renderMembershipEditor();
}

function membershipDeltas() {
    return Object.fromEntries(Object.keys(membershipLabels).map((kind) =>
        [kind, idDelta(S.managedChannelDetail[kind], membershipEditor.draft[kind])]));
}

function membershipDirty() {
    return !!membershipEditor && !!S.managedChannelDetail &&
        (Object.values(membershipDeltas()).some((delta) => delta.add.length || delta.remove.length) || membershipEditor.candidates.size > 0);
}

function confirmMembershipDiscard() {
    return !membershipBusy && (!membershipDirty() || window.confirm("未保存の参加設定を破棄して続けますか？"));
}

function renderMembershipEditor() {
    const editor = membershipEditor, detail = S.managedChannelDetail;
    if (!editor || !detail) return;
    const { tab, draft, adding } = editor;
    const readOnly = !!detail.archivedAt || !detail.capabilities.manageMembers;
    document.querySelectorAll("[data-membership-tab]").forEach((button) => {
        const kind = button.dataset.membershipTab, active = kind === tab;
        button.textContent = `${membershipLabels[kind]} (${draft[kind].size})`;
        button.setAttribute("aria-selected", String(active));
        button.tabIndex = active ? 0 : -1;
        button.disabled = membershipBusy;
        if (active) $("channelMembershipPanel").setAttribute("aria-labelledby", button.id);
    });
    $("channelMembershipHint").textContent = tab === "members"
        ? "グループ経由ではなく、ユーザー単位で参加しているメンバーです。公開チャンネルに自分で参加したユーザーも含みます。個別参加を解除しても、参加グループに所属していれば参加が続きます。" + (detail.type === "public" ? " 公開チャンネルでは解除後も再参加できます。" : "")
        : tab === "groups" ? "このグループに所属する有効なユーザーが参加できます。"
        : "管理者は個別参加メンバーにもなります。後任を追加してから自分を外せます。管理者の解除後も個別参加は維持されます。";
    $("channelMembershipSearch").value = editor.query;
    $("channelMembershipSort").value = editor.sort;
    $("addChannelMembers").classList.toggle("hidden", adding || readOnly);
    $("addChannelMembers").disabled = membershipBusy;
    $("channelCandidateActions").classList.toggle("hidden", !adding);
    // Role groups grant application rights and cannot be assigned to channels.
    const entries = tab === "groups"
        ? Array.from(S.groups, ([id, name]) => ({ id, name })).filter(({ id }) => S.groupKinds?.get(id) !== "role" || draft.groups.has(id))
        : (detail.users || []);
    const known = new Map(entries.map((entry) => [entry.id, entry]));
    for (const id of draft[tab]) if (!known.has(id)) known.set(id, { id, name: id, enabled: false });
    const eligible = [...known.values()].filter((entry) => adding ? !draft[tab].has(entry.id) && entry.enabled !== false : draft[tab].has(entry.id));
    const query = editor.query.trim().toLocaleLowerCase("ja-JP");
    const visible = eligible.filter((entry) => `${entry.name} ${entry.id}`.toLocaleLowerCase("ja-JP").includes(query));
    visible.sort((a, b) => (editor.sort === "name" ? a.name.localeCompare(b.name, "ja") : 0) || a.id.localeCompare(b.id, "ja"));
    $("channelMembershipCount").textContent = `${adding ? "追加候補" : "設定済み"}: ${visible.length} / ${eligible.length} 件`;
    const host = $("channelMembershipList");
    host.setAttribute("aria-label", adding ? "追加候補一覧" : "設定済み一覧");
    host.replaceChildren();
    for (const entry of visible) {
        const row = document.createElement(adding ? "label" : "div");
        row.className = "channel-membership-row";
        const identity = document.createElement("span");
        identity.className = "channel-membership-identity";
        const name = document.createElement("span"), id = document.createElement("small");
        name.textContent = entry.name;
        id.textContent = entry.id + (entry.enabled === false ? " · 無効" : "") + (tab === "members" && draft.managers.has(entry.id) ? " · 管理者" : "");
        identity.append(name, id);
        if (adding) {
            const check = document.createElement("input");
            check.type = "checkbox";
            check.className = "form-check-input";
            check.checked = editor.candidates.has(entry.id);
            check.onchange = () => {
                if (check.checked) editor.candidates.add(entry.id); else editor.candidates.delete(entry.id);
                updateMembershipActions();
            };
            row.append(check, identity);
        } else {
            const remove = document.createElement("button");
            remove.type = "button";
            remove.className = "btn btn-outline-secondary btn-sm";
            remove.textContent = tab === "members" ? "個別参加を解除" : tab === "managers" ? "管理者を解除" : "解除";
            remove.setAttribute("aria-label", `${entry.name} (${entry.id}) の${remove.textContent}`);
            const locked = tab === "members" && draft.managers.has(entry.id) || tab === "managers" && draft.managers.size === 1;
            remove.disabled = readOnly || membershipBusy || locked;
            if (locked) remove.title = tab === "members" ? "先に管理者から外してください" : "管理者は1名以上必要です";
            remove.onclick = () => {
                const index = visible.indexOf(entry), scroll = host.scrollTop;
                draft[tab].delete(entry.id);
                renderMembershipEditor();
                const buttons = host.querySelectorAll("button:not(:disabled)");
                (buttons[Math.min(index, buttons.length - 1)] || host).focus({ preventScroll: true });
                host.scrollTop = scroll;
            };
            row.append(identity, remove);
        }
        host.append(row);
    }
    if (!visible.length) {
        const empty = document.createElement("p");
        empty.className = "group-empty";
        empty.textContent = query ? "検索条件に一致する項目はありません。" : adding ? "追加できる候補はありません。" : "まだ設定されていません。「追加」から設定できます。";
        host.append(empty);
    }
    updateMembershipActions();
}

function updateMembershipActions() {
    const deltas = Object.values(membershipDeltas());
    const add = deltas.reduce((sum, delta) => sum + delta.add.length, 0);
    const remove = deltas.reduce((sum, delta) => sum + delta.remove.length, 0);
    const readOnly = !!S.managedChannelDetail.archivedAt || !S.managedChannelDetail.capabilities.manageMembers;
    $("channelMembershipChanges").textContent = membershipBusy ? "保存中…" : add || remove ? `未保存: 追加 ${add} 件・解除 ${remove} 件（設定項目数）` : "未保存の変更はありません";
    $("saveChannelMembership").disabled = membershipBusy || !(add || remove) || membershipEditor.adding;
    $("saveChannelMembership").classList.toggle("hidden", readOnly);
    $("resetChannelMembership").disabled = membershipBusy || !membershipDirty();
    $("resetChannelMembership").classList.toggle("hidden", readOnly);
    $("applyChannelCandidates").textContent = `選択した${membershipEditor.candidates.size}件を追加`;
    $("applyChannelCandidates").disabled = !membershipEditor.candidates.size;
}

async function loadChannelManagement(channelID) {
    const request = ++managementRequest;
    const detail = await api(`/api/channels/${encodeURIComponent(channelID)}/management`);
    if (request !== managementRequest) return;
    S.managedChannelDetail = detail;
    window.MinihubAdmin?.selected("channels", channelID);
    document.querySelectorAll(".managed-channel-row").forEach((row) => row.classList.toggle("selected", row.dataset.channelId === channelID));
    $("channelManagementEmpty").classList.add("hidden");
    $("channelManagementDetail").classList.remove("hidden");
    $("managedChannelTitle").textContent = detail.name;
    $("managedChannelID").textContent = detail.id;
    $("managedChannelName").value = detail.name;
    $("managedChannelType").value = detail.type;
    $("managedChannelArchived").classList.toggle("hidden", !detail.archivedAt);
    const canSettings = detail.capabilities.manageSettings && !detail.archivedAt;
    $("managedChannelName").disabled = !canSettings;
    $("managedChannelType").disabled = !canSettings;
    $("saveChannelSettings").classList.toggle("hidden", !canSettings);
    resetMembershipEditor();
    $("archiveChannel").classList.toggle("hidden", !detail.capabilities.archive);
    $("restoreChannel").classList.toggle("hidden", !detail.capabilities.restore);
}

const idDelta = (before, after) => {
    const oldSet = new Set(before || []), newSet = new Set(after || []);
    return { add: [...newSet].filter((id) => !oldSet.has(id)), remove: [...oldSet].filter((id) => !newSet.has(id)) };
};

// openChannelManagement loads the channel list and selects channelID. On the
// chat page it opens the modal; on the admin page the pane is already shown.
async function openChannelManagement(channelID = "") {
    const modal = $("channelManagementModal");
    if (modal) $("showArchivedChannels").checked = false;
    $("showArchivedChannels").closest("label").classList.toggle("hidden", S.me.role !== "admin");
    await loadManagedChannels(channelID);
    if (modal) bootstrap.Modal.getOrCreateInstance(modal).show();
}

$("manageCurrentChannel")?.addEventListener("click", () => S.channel && openChannelManagement(S.channel.id));
$("showArchivedChannels").onchange = () => {
    if (!confirmMembershipDiscard()) { $("showArchivedChannels").checked = !$("showArchivedChannels").checked; return; }
    loadManagedChannels(S.managedChannelDetail?.id || "").catch((error) => note(error.message, true));
};
$("channelManagementModal")?.addEventListener("hide.bs.modal", (event) => {
    if (!confirmMembershipDiscard()) event.preventDefault();
});
document.querySelectorAll("[data-membership-tab]").forEach((button, index, buttons) => {
    button.onclick = () => {
        if (membershipEditor.adding && membershipEditor.candidates.size && !window.confirm("追加候補の選択を破棄してタブを切り替えますか？")) return;
        Object.assign(membershipEditor, { tab: button.dataset.membershipTab, adding: false, candidates: new Set(), query: "" });
        renderMembershipEditor();
    };
    button.onkeydown = (event) => {
        const next = event.key === "ArrowRight" ? (index + 1) % buttons.length : event.key === "ArrowLeft" ? (index + buttons.length - 1) % buttons.length : event.key === "Home" ? 0 : event.key === "End" ? buttons.length - 1 : -1;
        if (next < 0) return;
        event.preventDefault();
        buttons[next].click();
        document.querySelector('[data-membership-tab][aria-selected="true"]').focus();
    };
});
$("channelMembershipSearch").oninput = (event) => { membershipEditor.query = event.target.value; renderMembershipEditor(); };
$("channelMembershipSort").onchange = (event) => { membershipEditor.sort = event.target.value; renderMembershipEditor(); };
$("addChannelMembers").onclick = () => {
    Object.assign(membershipEditor, { adding: true, candidates: new Set(), query: "" });
    renderMembershipEditor();
    $("channelMembershipSearch").focus();
};
$("cancelChannelCandidates").onclick = () => {
    Object.assign(membershipEditor, { adding: false, candidates: new Set(), query: "" });
    renderMembershipEditor();
    $("addChannelMembers").focus();
};
$("applyChannelCandidates").onclick = () => {
    const { draft, tab, candidates } = membershipEditor;
    for (const id of candidates) {
        draft[tab].add(id);
        if (tab === "managers") draft.members.add(id);
    }
    $("cancelChannelCandidates").click();
};
$("resetChannelMembership").onclick = () => {
    resetMembershipEditor();
    $("channelMembershipSearch").focus();
};

$("channelSettingsForm").onsubmit = async (event) => {
    event.preventDefault();
    const detail = S.managedChannelDetail, nextType = $("managedChannelType").value;
    if (!confirmMembershipDiscard()) return;
    if (detail.type === "public" && nextType === "private" && !window.confirm("現在の個別参加メンバーと参加グループを維持したまま非公開に変更します。続けますか？")) return;
    try {
        await api(`/api/channels/${encodeURIComponent(detail.id)}`, { method: "PATCH", body: JSON.stringify({ name: $("managedChannelName").value.trim(), type: nextType }) });
        await loadChannels();
        await loadManagedChannels(detail.id);
        if (S.channel?.id === detail.id) await select(detail.id);
        note("チャンネル設定を保存しました");
    } catch (error) { note(error.message, true); }
};

$("saveChannelMembership").onclick = async () => {
    if (membershipBusy || membershipEditor.adding) return;
    const detail = S.managedChannelDetail;
    const { managers, members, groups } = membershipDeltas();
    membershipBusy = true;
    renderMembershipEditor();
    try {
        await api(`/api/channels/${encodeURIComponent(detail.id)}/members`, { method: "PATCH", body: JSON.stringify({ addUsers: members.add, removeUsers: members.remove, addGroups: groups.add, removeGroups: groups.remove, addManagers: managers.add, removeManagers: managers.remove }) });
    } catch (error) {
        membershipBusy = false;
        renderMembershipEditor();
        note(error.message, true);
        return;
    }
    // The write succeeded. A later refresh failure must not offer the same edits for resubmission.
    for (const kind of Object.keys(membershipLabels)) detail[kind] = [...membershipEditor.draft[kind]];
    try {
        await loadChannels();
        await loadManagedChannels(detail.id);
        if (S.channel?.id === detail.id) {
            try { await select(detail.id); } catch { if (typeof clearSelectedChannel === "function") clearSelectedChannel(); }
        }
        note("チャンネルの参加設定を保存しました");
    } catch (error) { note(`保存は完了しましたが、画面の再読み込みに失敗しました: ${error.message}`, true); }
    finally { membershipBusy = false; renderMembershipEditor(); }
};

$("archiveChannel").onclick = async () => {
    const detail = S.managedChannelDetail;
    if (!confirmMembershipDiscard()) return;
    if (!window.confirm(`「${detail.name}」をアーカイブします。\n\n利用者の一覧から消え、投稿できなくなります。履歴と予定調整データは保持されます。`)) return;
    try {
        await api(`/api/channels/${encodeURIComponent(detail.id)}/archive`, { method: "POST" });
        if (S.channel?.id === detail.id && typeof clearSelectedChannel === "function") clearSelectedChannel();
        await loadChannels();
        await loadManagedChannels();
        note("チャンネルをアーカイブしました");
    } catch (error) { note(error.message, true); }
};

$("restoreChannel").onclick = async () => {
    const detail = S.managedChannelDetail;
    try {
        await api(`/api/channels/${encodeURIComponent(detail.id)}/restore`, { method: "POST" });
        await loadChannels();
        await loadManagedChannels(detail.id);
        note("チャンネルを復元しました");
    } catch (error) { note(error.message, true); }
};


window.openChannelManagement = openChannelManagement;
window.confirmMembershipDiscard = confirmMembershipDiscard;
