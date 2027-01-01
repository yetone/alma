import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { expect, it, onTestFinished, vi } from 'vitest';
import { HerdrService } from './index';

it('checks the old herdr directly before renaming a new board tab', async () => {
    const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'board-tab-'));
    onTestFinished(() => fs.rmSync(dataDir, { recursive: true, force: true }));
    const svc = new HerdrService({ dataDir });
    const tab = { tab_id: 't', label: 'A' };
    const pane = { pane_id: 'p', tab_id: 't', workspace_id: 'w' };
    vi.spyOn(svc.client, 'snapshot').mockResolvedValue({ tabs: [tab], panes: [pane] });
    const call = vi.spyOn(svc.client, 'call').mockResolvedValue({ ok: true });
    const rename = () => svc.call('tab.rename', { pane_id: 'p', tab_id: 't', if_label: 'A', label: 'B' });
    expect(await rename()).toBe(true);
    tab.label = 'Mine';
    expect(await rename()).toBe(false);
    tab.label = 'A';
    pane.tab_id = 'other';
    expect(await rename()).toBe(false);
    expect(call.mock.calls).toEqual([['tab.rename', { tab_id: 't', label: 'B' }, 10_000]]);
});
