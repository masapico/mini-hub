// Run with Playwright available on NODE_PATH; optionally set BROWSER_PATH.
// Uses intercepted HTTP fixtures only; no running service or real user data.
const { chromium } = require('playwright');
const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');

async function assertModalFits(page, modalID) {
    await page.evaluate(id => new Promise(resolve => {
        const modal = $(id);
        modal.addEventListener('shown.bs.modal', resolve, { once: true });
        bootstrap.Modal.getOrCreateInstance(modal).show();
    }), modalID);
    await page.locator(`#${modalID}`).waitFor({ state: 'visible' });
    for (const [width, zoom] of [[1440, 1], [1024, 1], [900, 1], [768, 1], [1024, 1.25]]) {
        await page.setViewportSize({ width, height: 900 });
        await page.evaluate(value => { document.documentElement.style.zoom = String(value); }, zoom);
        const layout = await page.locator(`#${modalID}`).evaluate(modal => {
            const dialog = modal.querySelector('.modal-dialog').getBoundingClientRect();
            const content = modal.querySelector('.user-modal').getBoundingClientRect();
            const body = modal.querySelector('.modal-body');
            return {
                insideDialog: content.left >= dialog.left - 1 && content.right <= dialog.right + 1,
                insideViewport: content.left >= 0 && content.right <= innerWidth,
                bodyOverflow: body.scrollWidth > body.clientWidth + 1,
            };
        });
        assert(layout.insideDialog && layout.insideViewport && !layout.bodyOverflow, `${modalID} at ${width}px, ${zoom * 100}%: ${JSON.stringify(layout)}`);
    }
    await page.evaluate(() => { document.documentElement.style.zoom = ''; });
    await page.evaluate(id => bootstrap.Modal.getOrCreateInstance($(id)).hide(), modalID);
    await page.locator(`#${modalID}`).waitFor({ state: 'hidden' });
}

(async () => {
    const browser = await chromium.launch({ headless: true, ...(process.env.BROWSER_PATH ? { executablePath: process.env.BROWSER_PATH } : {}) });
    try {
        const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
        const errors = [];
        page.on('pageerror', error => errors.push(error.message));
        const users = Array.from({ length: 500 }, (_, i) => ({ id: `u${String(i).padStart(3, '0')}`, name: `ユーザー${String(499 - i).padStart(3, '0')}`, enabled: i !== 499 }));
        users[1].name = users[2].name = '同名';
        let detail = { id: 'general', name: '全社連絡', type: 'public', members: ['u000', 'u499'], managers: ['u000'], groups: ['sales'], users, effectiveMembers: [], capabilities: { manageSettings: true, manageMembers: true, archive: true, restore: false } };
        let failSave = false, posted, roleGroupsPatch;
        const creations = [];
        const serve = async route => {
            const request = route.request(), p = new URL(request.url()).pathname;
            const fromAdmin = (request.headers().referer || '').includes('/admin');
            if (request.method() === 'POST' && ['/api/channels', '/api/groups', '/api/users', '/api/admin/ai-accounts'].includes(p)) creations.push(p);
            // The chat page is driven by hand; the admin page boots as an administrator.
            if (p === '/api/me') return fromAdmin
                ? route.fulfill({ json: { id: 'u000', name: '管理者', role: 'admin', csrfToken: 'csrf' } })
                : route.fulfill({ status: 503, json: { error: 'fixture bootstrap' } });
            if (p === '/api/groups') return route.fulfill({ json: [{ id: 'sales', name: '営業' }, { id: 'dev', name: '開発' }, { id: 'hrns-admin', name: 'duckhrns管理', kind: 'role' }] });
            if (['/api/users', '/api/users/directory', '/api/admin/webhooks'].includes(p)) return route.fulfill({ json: [] });
            if (p === '/api/admin/oidc-clients') return route.fulfill({ json: [{ id: 'duckhrns', name: 'duckhrns', allowedGroups: ['hrns-admin'] }] });
            const roleDetail = { id: 'hrns-admin', name: 'duckhrns管理', kind: 'role', groups: ['sales'], assignedGroups: [{ id: 'sales', name: '営業' }], members: [{ id: 'u001', name: '経由ユーザー', role: 'user', enabled: true, via: ['sales'] }, { id: 'u002', name: '個別ユーザー', role: 'user', enabled: true, via: ['direct'] }], channels: [] };
            if (p === '/api/groups/hrns-admin') return route.fulfill({ json: roleDetail });
            if (p === '/api/groups/hrns-admin/groups') {
                roleGroupsPatch = request.postDataJSON();
                return route.fulfill({ json: { ...roleDetail, groups: ['sales', 'dev'], assignedGroups: [...roleDetail.assignedGroups, { id: 'dev', name: '開発' }] } });
            }
            if (p === '/api/users/u001/access') return route.fulfill({ json: { userId: 'u001', groups: [{ id: 'sales', name: '営業' }], roles: [{ id: 'hrns-admin', name: 'duckhrns管理', via: ['sales'] }], effectiveGroups: ['sales', 'hrns-admin'], apps: [{ id: 'duckhrns', name: 'duckhrns', via: ['hrns-admin'] }, { id: 'portal', name: 'ポータル', everyone: true }] } });
            if (p === '/api/channels/general/members') {
                posted = request.postDataJSON();
                if (failSave) return route.fulfill({ status: 500, json: { error: '保存失敗テスト' } });
                for (const [kind, suffix] of [['members', 'Users'], ['managers', 'Managers'], ['groups', 'Groups']]) {
                    detail[kind] = [...new Set([...detail[kind], ...posted['add' + suffix]])].filter(id => !posted['remove' + suffix].includes(id));
                }
                return route.fulfill({ json: detail });
            }
            if (p === '/api/channels/general/management') return route.fulfill({ json: detail });
            if (p === '/api/channels') return route.fulfill({ json: detail.managers.includes('u000') ? [detail] : [] });
            if (p === '/api/ai-accounts' || p === '/api/admin/ai-accounts') return route.fulfill({ json: [] });
            if (p.startsWith('/api/')) return route.fulfill({ json: {} });
            const pageFile = { '/': 'index.html', '/admin': 'admin.html' }[p];
            const file = path.join(__dirname, '..', 'web', pageFile || p);
            let body = fs.readFileSync(file);
            if (pageFile) body = Buffer.from(body.toString().replaceAll('{{.BasePath}}', '').replaceAll('{{.WorkspaceTitle}}', 'minihub').replaceAll('{{.NetworkPathMode}}', 'copy'));
            await route.fulfill({ body, contentType: p.endsWith('.css') ? 'text/css' : p.endsWith('.js') ? 'text/javascript' : p.endsWith('.svg') ? 'image/svg+xml' : 'text/html' });
        };
        await page.route('http://chat.test/**', serve);
        await page.goto('http://chat.test/');
        await page.evaluate(async () => {
            S.me = { id: 'u000', name: '管理者', role: 'admin' };
            S.directory = new Map([['u000', '管理者']]);
            S.groups = new Map([['sales', '営業'], ['dev', '開発']]);
            await openChannelManagement();
        });
        const rows = page.locator('.channel-membership-row');
        await page.locator('#channelManagementModal').waitFor({ state: 'visible' });
        assert.equal(await rows.count(), 2);
        assert(await rows.filter({ hasText: 'u000' }).getByRole('button').isDisabled());
        assert(await rows.filter({ hasText: '無効' }).getByRole('button').isEnabled());
        await page.locator('#addChannelMembers').click();
        assert.equal(await rows.count(), 498);
        await page.locator('#channelMembershipSearch').fill('同名');
        assert.equal(await rows.count(), 2);
        assert((await rows.first().innerText()).includes('u001'));
        await rows.first().getByRole('checkbox').check();
        await page.locator('#channelMembershipSearch').fill('u003');
        await rows.first().getByRole('checkbox').check();
        await page.locator('#channelMembershipSort').selectOption('id');
        assert.equal(await page.locator('#applyChannelCandidates').innerText(), '選択した2件を追加');
        await page.locator('#applyChannelCandidates').click();
        assert.equal(await rows.count(), 4);
        await page.locator('#channelTabGroups').click();
        assert.equal(await rows.count(), 1);
        // Role groups are never offered as channel groups.
        await page.evaluate(() => { S.groupKinds = new Map([['dev', 'role']]); });
        await page.locator('#addChannelMembers').click();
        assert.equal(await rows.count(), 0);
        await page.locator('#cancelChannelCandidates').click();
        await page.evaluate(() => { S.groupKinds = new Map(); });
        await page.locator('#channelTabManagers').click();
        assert(await rows.first().getByRole('button').isDisabled());
        await page.locator('#addChannelMembers').click();
        await page.locator('#channelMembershipSearch').fill('u004');
        await rows.first().getByRole('checkbox').check();
        await page.locator('#applyChannelCandidates').click();
        assert.equal(await rows.count(), 2);
        await page.locator('#channelTabMembers').click();
        assert.equal(await rows.count(), 5);
        assert(await rows.filter({ hasText: 'u004' }).getByRole('button').isDisabled());
        // Closing with edits can be cancelled without losing the draft.
        page.once('dialog', dialog => dialog.dismiss());
        await page.locator('#channelManagementModal .btn-close').click();
        assert(await page.locator('#channelManagementModal').isVisible());
        // A failed save preserves all edits and leaves retry enabled.
        failSave = true;
        await page.locator('#saveChannelMembership').click();
        await page.waitForFunction(() => !membershipBusy);
        assert.equal(await rows.count(), 5);
        assert(await page.locator('#saveChannelMembership').isEnabled());
        assert.deepEqual(posted.addUsers.sort(), ['u001', 'u003', 'u004']);
        assert.deepEqual(posted.addManagers, ['u004']);
        failSave = false;
        await page.locator('#saveChannelMembership').click();
        await page.waitForFunction(() => !membershipBusy && !membershipDirty());
        assert(await page.locator('#saveChannelMembership').isDisabled());
        // Candidate cancellation and keyboard tab navigation.
        await page.locator('#addChannelMembers').click();
        await page.locator('#channelMembershipSearch').fill('u005');
        await rows.first().getByRole('checkbox').check();
        await page.locator('#cancelChannelCandidates').click();
        assert.equal(await rows.count(), 5);
        await page.locator('#channelTabMembers').focus();
        await page.keyboard.press('ArrowRight');
        assert.equal(await page.locator('#channelTabGroups').getAttribute('aria-selected'), 'true');
        await page.locator('#channelTabMembers').click();
        await rows.filter({ hasText: 'u001' }).getByRole('button').click();
        await page.locator('#resetChannelMembership').click();
        assert.equal(await rows.count(), 5);
        // Render a full roster and verify list scrolling with visible toolbar/footer.
        detail.members = users.map(user => user.id);
        await page.evaluate(() => loadChannelManagement('general'));
        for (const [width, height] of [[1440, 900], [1024, 900], [900, 900], [768, 900], [360, 740]]) {
            await page.setViewportSize({ width, height });
            await page.locator('#channelMembershipList').evaluate(el => { el.scrollTop = el.scrollHeight; });
            assert(await page.evaluate(() => {
                const list = document.getElementById('channelMembershipList');
                const save = document.getElementById('saveChannelMembership').getBoundingClientRect();
                const search = document.getElementById('channelMembershipSearch').getBoundingClientRect();
                const dialog = document.querySelector('#channelManagementModal .modal-dialog').getBoundingClientRect();
                const content = document.querySelector('#channelManagementModal .user-modal').getBoundingClientRect();
                return list.scrollHeight > list.clientHeight && save.bottom <= innerHeight && search.top > 0 && document.documentElement.scrollWidth <= innerWidth && content.left >= dialog.left - 1 && content.right <= dialog.right + 1;
            }), `layout at ${width}`);
            if (process.env.SCREENSHOT_DIR) await page.screenshot({ path: path.join(process.env.SCREENSHOT_DIR, `channel-management-${width}.png`) });
        }
        // Archived channels remain searchable but cannot be modified.
        detail.archivedAt = '2026-09-16T00:00:00Z';
        await page.evaluate(() => loadChannelManagement('general'));
        assert(await page.locator('#addChannelMembers').isHidden());
        assert.equal(await page.locator('.channel-membership-row button:enabled').count(), 0);
        detail.archivedAt = null;
        detail.type = 'private';
        await page.evaluate(() => loadChannelManagement('general'));
        assert(!(await page.locator('#channelMembershipHint').innerText()).includes('解除後も再参加'));
        await page.locator('#channelMembershipSearch').fill('not-a-user');
        assert.equal(await rows.count(), 0);
        // Giving up management must return to an empty manageable-channel list.
        await page.evaluate(() => { S.me.role = 'user'; });
        await page.locator('#channelTabManagers').click();
        await rows.filter({ hasText: 'u000' }).getByRole('button').click();
        await page.locator('#saveChannelMembership').click();
        await page.waitForFunction(() => !membershipBusy && S.managedChannelDetail === null);
        assert(await page.locator('#channelManagementEmpty').isVisible());
        await page.evaluate(() => bootstrap.Modal.getOrCreateInstance($('channelManagementModal')).hide());
        await page.locator('#channelManagementModal').waitFor({ state: 'hidden' });
        await page.evaluate(() => {
            const longID = 'a'.repeat(64), longName = '長い表示名'.repeat(20);
            $('channelManagementEmpty').classList.add('hidden');
            $('channelManagementDetail').classList.remove('hidden');
            $('managedChannelTitle').textContent = longName;
            $('managedChannelID').textContent = longID;
        });
        await assertModalFits(page, 'channelManagementModal');
        await page.locator('#changePassword').evaluate(button => button.classList.remove('hidden'));
        const profileButtons = await page.locator('.profile-main').evaluate(profile => {
            const password = profile.querySelector('#changePassword').getBoundingClientRect();
            const logout = profile.querySelector('#logout').getBoundingClientRect();
            return { password: [password.width, password.height], logout: [logout.width, logout.height], inside: logout.right <= profile.getBoundingClientRect().right };
        });
        assert.deepEqual(profileButtons.password, profileButtons.logout);
        assert(profileButtons.inside);

        // Admin page: hash routes, Back, long content and ID checks.
        const admin = await browser.newPage({ viewport: { width: 1440, height: 900 } });
        admin.on('pageerror', error => errors.push(error.message));
        await admin.route('http://chat.test/**', serve);
        await admin.goto('http://chat.test/admin#groups');
        await admin.locator('#pane-groups').waitFor({ state: 'visible' });
        assert.equal(await admin.locator('[data-pane-link="groups"]').getAttribute('aria-current'), 'page');
        // Organization groups and roles (アプリ権限) are listed under separate menus.
        let groupList = await admin.locator('#groupList').innerText();
        assert(groupList.includes('営業') && !groupList.includes('hrns-admin'), groupList);
        await admin.locator('[data-pane-link="roles"]').click();
        await admin.waitForFunction(() => $('groupModalTitle').textContent === 'アプリ権限');
        assert(await admin.locator('#pane-groups').isVisible());
        assert.equal(await admin.locator('[data-pane-link="roles"]').getAttribute('aria-current'), 'page');
        groupList = await admin.locator('#groupList').innerText();
        assert(groupList.includes('hrns-admin') && !groupList.includes('営業'), groupList);
        assert.equal(await admin.locator('#newGroup').innerText(), 'ロールを作成');
        // A role linked under the groups menu opens under アプリ権限, with the apps it signs in to.
        await admin.evaluate(() => { location.hash = '#groups/hrns-admin'; });
        await admin.waitForFunction(() => location.hash === '#roles/hrns-admin' && !$('groupDetail').classList.contains('hidden'));
        assert(await admin.locator('#groupChannelsSection').isHidden());
        await admin.waitForFunction(() => $('groupApps').textContent.includes('duckhrns'));
        assert.equal(await admin.locator('#changeGroupKind').innerText(), '所属グループに変更');
        // Organization groups assigned to the role; members through a group cannot be removed here.
        assert(await admin.locator('#roleGroupsSection').isVisible());
        assert(await admin.locator('#groupRolesSection').isHidden());
        assert((await admin.locator('#roleGroups').innerText()).includes('営業'));
        assert.deepEqual(await admin.locator('#roleGroupCandidate option').evaluateAll(options => options.map(option => option.value)), ['dev']);
        assert(await admin.locator('#groupMembers input[value="u001"]').isDisabled());
        assert(await admin.locator('#groupMembers input[value="u002"]').isEnabled());
        assert((await admin.locator('#groupMembers').innerText()).includes('「営業」経由'));
        assert.equal(await admin.locator('#groupMemberCount').innerText(), '2 名（個別付与 1 名）');
        await admin.locator('#addRoleGroup').click();
        await admin.waitForFunction(() => $('roleGroups').textContent.includes('開発'));
        assert.deepEqual(roleGroupsPatch, { add: ['dev'], remove: [] });
        await admin.locator('[data-pane-link="groups"]').click();
        await admin.waitForFunction(() => $('groupModalTitle').textContent === 'グループ');
        await admin.locator('[data-pane-link="ai"]').click();
        await admin.locator('#pane-ai').waitFor({ state: 'visible' });
        await admin.goBack();
        await admin.locator('#pane-groups').waitFor({ state: 'visible' });
        assert(await admin.locator('#pane-ai').isHidden());
        await admin.locator('[data-pane-link="users"]').click();
        await admin.locator('#pane-users').waitFor({ state: 'visible' });
        assert.equal(await admin.locator('#editgroups input[type=checkbox]').count(), 2);
        assert.deepEqual(await admin.locator('#editroles input[type=checkbox]').evaluateAll(inputs => inputs.map(input => input.value)), ['hrns-admin']);
        // The user editor summarizes groups, roles (direct or through a group) and apps.
        await admin.evaluate(() => editUser({ id: 'u001', name: '経由ユーザー', role: 'user', enabled: true, groups: ['sales'] }, null));
        await admin.waitForFunction(() => $('userAccessBody').textContent.includes('ポータル'));
        const accessText = await admin.locator('#userAccessBody').innerText();
        for (const expected of ['所属グループ', '営業', 'duckhrns管理', '「営業」経由', '「duckhrns管理」で許可', '全員に許可'])
            assert(accessText.includes(expected), accessText);
        // A second click clears a checked group, even the only one.
        const salesGroup = admin.locator('#editgroups input[value="sales"]');
        assert.equal(await salesGroup.isChecked(), true);
        await salesGroup.click();
        assert.equal(await salesGroup.isChecked(), false);
        await salesGroup.click();
        assert.equal(await salesGroup.isChecked(), true);
        await admin.evaluate(() => {
            const longID = 'a'.repeat(64), longName = '長い表示名'.repeat(20);
            const user = document.createElement('button');
            user.className = 'user';
            user.innerHTML = '<span class="user-avatar">長</span><span class="user-copy"><b></b><small></small></span><span class="user-role">管理者</span>';
            user.querySelector('b').textContent = longName;
            user.querySelector('small').textContent = longID;
            $('userList').append(user);
            $('one').classList.add('hidden');
            $('editUser').classList.remove('hidden');
            $('editgroups').append(groupCheckRow(longID, longName, longID, false));
            $('groupEmpty').classList.add('hidden');
            $('groupDetail').classList.remove('hidden');
            $('groupDetailTitle').textContent = longName;
            $('groupDetailID').textContent = longID;
        });
        for (const pane of ['users', 'groups', 'channels']) {
            await admin.evaluate(name => { location.hash = name; }, pane);
            await admin.locator(`#pane-${pane}`).waitFor({ state: 'visible' });
            for (const [width, zoom] of [[1440, 1], [1024, 1], [900, 1], [768, 1], [360, 1], [1024, 1.25]]) {
                await admin.setViewportSize({ width, height: 900 });
                await admin.evaluate(value => { document.documentElement.style.zoom = String(value); }, zoom);
                const layout = await admin.evaluate(name => {
                    const pane = document.getElementById(`pane-${name}`).getBoundingClientRect();
                    return { pageOverflow: document.documentElement.scrollWidth > innerWidth + 1, insideViewport: pane.left >= 0 && pane.right <= innerWidth + 1 };
                }, pane);
                assert(!layout.pageOverflow && layout.insideViewport, `admin ${pane} at ${width}px, ${zoom * 100}%: ${JSON.stringify(layout)}`);
                if (process.env.SCREENSHOT_DIR && zoom === 1) await admin.screenshot({ path: path.join(process.env.SCREENSHOT_DIR, `admin-${pane}-${width}.png`) });
            }
            await admin.evaluate(() => { document.documentElement.style.zoom = ''; });
        }
        // A full-width character in an ID is shown while typing and blocks the request.
        await admin.setViewportSize({ width: 1440, height: 900 });
        await admin.locator('#addChannel').click();
        await admin.locator('#channelCreatePanel').waitFor({ state: 'visible' });
        await admin.locator('#cname').fill('全角テスト');
        await admin.locator('#cid').fill('s_00４012z');
        assert((await admin.locator('#cidError').innerText()).startsWith('5文字目の「４」は使用できません（全角文字です）'));
        await admin.locator('#createChannelSubmit').click();
        await admin.locator('#cid').fill('s_004012z');
        assert(await admin.locator('#cidError').isHidden());
        assert(await admin.locator('#cid').evaluate(input => input.checkValidity()));
        await admin.locator('#cancelChannelCreate').click();
        assert(await admin.locator('#channelCreatePanel').isHidden());
        for (const [field, form] of [['gid', 'groupForm'], ['aiID', 'aiForm'], ['newid', 'one']]) {
            const state = await admin.evaluate(([field, form]) => {
                const input = $(field);
                input.disabled = false;
                input.value = 'ａbc';
                input.dispatchEvent(new Event('input'));
                const invalid = { valid: input.checkValidity(), message: $(`${field}Error`).textContent };
                $(form).requestSubmit();
                input.value = 'abc';
                input.dispatchEvent(new Event('input'));
                return { ...invalid, fixed: input.checkValidity(), cleared: $(`${field}Error`).textContent === '' };
            }, [field, form]);
            assert.equal(state.valid, false, field);
            assert(state.message.startsWith('1文字目の「ａ」は使用できません（全角文字です）'), field);
            assert(state.fixed && state.cleared, field);
        }
        await admin.evaluate(() => {
            $('bulktext').value = 'u1\t佐藤\tpassword-0001\nｕ2\t鈴木\tpassword-0002';
            $('bulk').requestSubmit();
        });
        await admin.waitForFunction(() => document.body.innerText.includes('2行目: 1文字目の「ｕ」は使用できません'));
        assert.deepEqual(creations, []);
        assert.deepEqual(errors, []);
        console.log('Channel management browser scenarios passed (500 users; desktop/mobile; draft/save/delegation; admin page).');
    } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
