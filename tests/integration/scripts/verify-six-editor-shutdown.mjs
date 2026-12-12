import { reopenEditor } from "./browser-scenarios/editors.mjs";
import { assertEditorFixture, editorEnvironment } from "./editor-fixture.mjs";
import { browserTools } from "./browser-dependencies.mjs";
import { saveBrowserTrace } from './browser-trace.mjs';
import { readFile, writeFile, mkdir } from 'node:fs/promises';
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { resolve } from 'node:path';
const { chromium, expect } = browserTools();
const [manifestPath, only, outputRoot] = process.argv.slice(2);
const manifest = JSON.parse(await readFile(manifestPath, 'utf8'));
let failures = 0;
const selected = Object.entries(manifest).filter(([app]) => !only || app === only);
if (!selected.length) throw Error('Missing synthetic editor fixture');
for (const [app, f] of selected) await assertEditorFixture(manifestPath, app, f);
const browser = await chromium.launch({ channel: 'chrome', headless: true });
try {
    for (const [app, f] of selected) {
        const out = resolve(outputRoot, app);
        await mkdir(out, { recursive: true });
        const ctx = await browser.newContext({ viewport: { width: 1440, height: 1000 } });
        await ctx.addCookies(Object.entries(f.cookies).map(([name, value]) => ({ name, value, url: f.origin })));
        await ctx.tracing.start({ screenshots: true, snapshots: true });
        const env = editorEnvironment(f.control);
        const cli = async (action) => JSON.parse((await promisify(execFile)(f.control.binary, [action, '--data-root', f.control.dataRoot, ...(action === 'start' ? ['--port', new URL(f.origin).port, '--web-root', f.control.webRoot] : [])], { env, timeout: 60000 })).stdout);
        await promisify(execFile)(f.control.binary, ['stop', '--data-root', f.control.dataRoot, '--discard'], { env, timeout: 60000 });
        await cli('start');
        let page = await ctx.newPage();
        const result = { app, steps: [], requests: [] };
        ctx.on('response', r => {
            const method = r.request().method();
            const { origin, pathname } = new URL(r.url());
            if (origin === f.origin && method !== 'GET' && pathname.startsWith('/v1/'))
                result.requests.push({ method, path: pathname, status: r.status() });
        });
        let projectNumber = 0;
        async function setup(p) {
            await p.goto(f.origin + '/apps/' + app);
            if (app !== 'audio-annotation' && app !== 'galgame-workshop') {
                await reopenEditor(app, {
                    page: p, expect, steps: [], output: out, prefix: 'Go 页面验收' + (++projectNumber),
                });
            }
            else if (app === 'galgame-workshop') {
                await p.getByRole('button', { name: '新建工程', exact: true }).click();
                await p.getByRole('button', { name: '进入编辑器', exact: false }).click();
                await p.getByRole('button', { name: '添加第一个 Block', exact: false }).click();
                await expect.poll(() => p.locator('.galgame-editor-project img').evaluate(
                    image => image.complete && image.naturalWidth > 0,
                )).toBe(true);
                await p.screenshot({ path: out + '/galgame-insert.png' });
                await p.getByRole('button', { name: '旁白', exact: true }).click();
                await p.locator('.galgame-narration-card').first().dblclick();
            }
            else {
                const wav = Buffer.alloc(16044);
                wav.write('RIFF');
                wav.writeUInt32LE(wav.length - 8, 4);
                wav.write('WAVEfmt ', 8);
                wav.writeUInt32LE(16, 16);
                wav.writeUInt16LE(1, 20);
                wav.writeUInt16LE(1, 22);
                wav.writeUInt32LE(8000, 24);
                wav.writeUInt32LE(16000, 28);
                wav.writeUInt16LE(2, 32);
                wav.writeUInt16LE(16, 34);
                wav.write('data', 36);
                wav.writeUInt32LE(16000, 40);
                const headers = { Origin: f.origin, 'X-CSRF-Token': Object.entries(f.cookies).find(([k]) => k.endsWith('_csrf'))[1] };
                const uploaded = await ctx.request.post(f.origin + '/v1/files', { headers, multipart: { upload: { name: 'synthetic.wav', mimeType: 'audio/wav', buffer: wav } } });
                expect(uploaded.ok()).toBe(true);
                const asset = (await uploaded.json()).id;
                const response = await ctx.request.post(f.origin + '/v1/audio-annotation/projects', { headers, data: { title: '退出验收' + Date.now(), asset_id: asset } });
                expect(response.ok()).toBe(true);
                const project = await response.json();
                await p.goto(f.origin + '/apps/audio-annotation/projects/' + project.id);
            }
            return { url: p.url() };
        }
        function field(p) {
            return app === 'visual-workshop' ? p.locator('.canvas-node.text textarea') :
                app === 'presentation-workshop' ? p.getByRole('textbox', { name: '演示者备注', exact: true }) :
                    app === 'video-editor' ? p.getByLabel('颜色', { exact: true }) :
                        app === 'thought-workshop' ? p.getByRole('textbox', { name: '笔记正文', exact: true }) :
                            app === 'galgame-workshop' ? p.getByRole('textbox', { name: '旁白正文', exact: true }).first() : p.locator('textarea').first();
        }
        async function ready(p) {
            if (app === 'presentation-workshop') {
                await p.getByRole('button', { name: '幻灯片 1', exact: true }).click();
                await p.getByRole('button', { name: '演示者备注', exact: false }).click();
            }
            if (app === 'galgame-workshop' && !await field(p).isVisible()) {
                await p.locator('.galgame-narration-card').first().dblclick();
            }
            if (app === 'video-editor')
                await p.locator('[data-clip-id]').click();
            await expect(field(p)).toBeVisible();
        }
        async function check(p, value) { if (['thought-workshop', 'galgame-workshop'].includes(app))
            await expect(field(p)).toContainText(value);
        else
            await expect(field(p)).toHaveValue(value); }
        try {
            const a = await setup(page);
            await ready(page);
            const value = app === 'video-editor' ? '#654321' : '立即停服_' + app;
            // No screenshot or save action between fill and the real stop command.
            await field(page).fill(value);
            const stopped = await cli('stop');
            expect(stopped.running).toBe(false);
            await page.close();
            await cli('start');
            page = await ctx.newPage();
            await page.goto(a.url);
            await ready(page);
            await check(page, value);
            result.steps.push('immediate-stop-reopen');
            await page.screenshot({ path: out + '/immediate.png' });
            // Independent documents in two windows.
            const second = await ctx.newPage();
            const b = await setup(second);
            await ready(second);
            const va = app === 'video-editor' ? '#112233' : '窗口A_' + app, vb = app === 'video-editor' ? '#445566' : '窗口B_' + app;
            await field(page).fill(va);
            await field(second).fill(vb);
            expect((await cli('stop')).running).toBe(false);
            await page.close();
            await second.close();
            await cli('start');
            page = await ctx.newPage();
            await page.goto(a.url);
            await ready(page);
            await check(page, va);
            const readB = await ctx.newPage();
            await readB.goto(b.url);
            await ready(readB);
            await check(readB, vb);
            result.steps.push('two-windows-independent-stop-reopen');
            await readB.screenshot({ path: out + '/two-windows.png' });
            await readB.close();
            // Same document: force both saves to begin with the same real revision.
            const conflict = await ctx.newPage();
            await conflict.goto(a.url);
            await ready(conflict);
            const ca = app === 'video-editor' ? '#abcdef' : '冲突A_' + app, cb = app === 'video-editor' ? '#fedcba' : '冲突B_' + app;
            const priorWrites = result.requests.length;
            await field(page).fill(ca);
            await field(conflict).fill(cb);
            let refused = false;
            try {
                await cli('stop');
            }
            catch (error) {
                if (!error.stderr?.includes('editor_save_failed')) throw error;
                refused = true;
            }
            expect(refused).toBe(true);
            expect(result.requests.slice(priorWrites).some(r =>
                r.status === 409 && !r.path.startsWith('/v1/app/'))).toBe(true);
            expect((await cli('status')).running).toBe(true);
            await check(page, ca);
            await check(conflict, cb);
            await expect.poll(() => page.locator('#root').evaluate(e => e.inert)).toBe(false);
            await expect.poll(() => conflict.locator('#root').evaluate(e => e.inert)).toBe(false);
            result.steps.push('same-document-conflict-preserves-both');
            await conflict.screenshot({ path: out + '/conflict.png' });
            // Resolve through the visible conflict controls, then stop and read back.
            let resolved = false;
            for (const current of [page, conflict]) {
                const adopt = current.getByRole('button', { name: /^(载入服务器版本|加载服务器版本|采用服务器版本)$/ });
                if (await adopt.count()) {
                    await adopt.first().click();
                    resolved = true;
                }
                if (app === 'video-editor' && await current.getByRole('button', { name: /查看未保存操作/ }).count()) {
                    await current.getByRole('button', { name: /查看未保存操作/ }).click();
                    await current.getByRole('button', { name: '放弃未保存操作', exact: true }).click();
                    resolved = true;
                }
            }
            expect(resolved).toBe(true);
            await page.reload();
            await ready(page);
            const chosen = await field(page).evaluate(e => e.isContentEditable ? e.textContent : e.value);
            expect([ca, cb]).toContain(chosen);
            await conflict.reload();
            await ready(conflict);
            await check(conflict, chosen);
            expect((await cli('stop')).running).toBe(false);
            await page.close();
            await conflict.close();
            await cli('start');
            page = await ctx.newPage();
            await page.goto(a.url);
            await ready(page);
            await check(page, chosen);
            result.steps.push('resolve-conflict-stop-reopen');
            // A deliberate discard in one window must still save the other window.
            const other = await ctx.newPage();
            await other.goto(b.url);
            await ready(other);
            const keep = app === 'video-editor' ? '#334455' : '保留另一个窗口_' + app;
            await field(page).fill(app === 'video-editor' ? '#998877' : '明确放弃本窗口');
            await field(other).fill(keep);
            await page.evaluate(async (application) => {
                const detail = { application, discard: true, pending: [] };
                window.dispatchEvent(new CustomEvent('fpl:close-editor-session', { detail }));
                if (!detail.pending.length)
                    throw Error('No mounted editor');
                await Promise.all(detail.pending);
            }, 'dsh-' + app);
            expect((await cli('stop')).running).toBe(false);
            await page.close();
            await other.close();
            await cli('start');
            page = await ctx.newPage();
            await page.goto(b.url);
            await ready(page);
            await check(page, keep);
            result.steps.push('discard-one-window-saves-other');
            if (app === 'visual-workshop') {
                let delayed = false;
                await page.route('**/v1/visual-workshop/projects/**/canvas', async (route) => {
                    if (route.request().method() === 'PUT' && !delayed) {
                        delayed = true;
                        await new Promise(resolve => setTimeout(resolve, 11000));
                    }
                    await route.continue();
                });
                const slow = '十一秒保存仍可正常退出';
                await field(page).fill(slow);
                expect((await cli('stop')).running).toBe(false);
                expect(delayed).toBe(true);
                await page.close();
                await cli('start');
                page = await ctx.newPage();
                await page.goto(b.url);
                await ready(page);
                await check(page, slow);
                result.steps.push('eleven-second-save-stop-reopen');
            }
            if (app === 'presentation-workshop') {
                await page.getByRole('button', { name: '从头放映', exact: true }).click();
                await expect(page.getByRole('dialog')).toBeVisible();
                expect((await cli('stop')).running).toBe(false);
                result.steps.push('readonly-preview-allows-stop');
            }
            result.status = 'passed';
        }
        catch (e) {
            failures++;
            result.status = 'failed';
            result.error = Object.values(f.cookies).filter(Boolean).reduce(
                (message, secret) => message.replaceAll(secret, '[redacted]'), String(e),
            ).slice(0, 1200);
            await page.screenshot({ path: out + '/failure.png' }).catch(() => { });
            console.error(app, result.error);
        }
        finally {
            await writeFile(out + '/result.json', JSON.stringify(result, null, 2));
            await saveBrowserTrace(ctx, out, Object.values(f.cookies));
            await ctx.close();
        }
        console.log(JSON.stringify(result));
    }
} finally {
    await browser.close();
}
if (failures)
    process.exitCode = 1;
