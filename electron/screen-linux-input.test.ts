import { expect, it, vi } from 'vitest';
import { createLinuxInput } from './screen-linux';

vi.mock('./headless/electron-shim', () => ({}));
const commands: string[][] = [];
vi.mock('node:child_process', () => ({
    execFile(tool: string, args: string[], _opts: unknown, done: (err: null) => void) {
        commands.push([tool, ...args]);
        done(null);
    },
}));

it('sends X11 buttons without waiting for motion at the current position', async () => {
    const input = createLinuxInput(() => ({ d: { bounds: { x: 100, y: 0, width: 800, height: 600 }, scaleFactor: 2 } }));
    for (const action of ['move', 'click', 'down', 'up', 'double', 'right', 'middle'] as const) {
        await input({ kind: 'pointer', action, x: 0.5, y: 0.25 });
    }
    expect(commands).toEqual([
        ['xdotool', 'mousemove', '1000', '300'],
        ['xdotool', 'mousemove', '1000', '300', 'click', '1'],
        ['xdotool', 'mousemove', '1000', '300', 'mousedown', '1'],
        ['xdotool', 'mousemove', '1000', '300', 'mouseup', '1'],
        ['xdotool', 'mousemove', '1000', '300', 'click', '--repeat', '2', '--delay', '30', '1'],
        ['xdotool', 'mousemove', '1000', '300', 'click', '3'],
        ['xdotool', 'mousemove', '1000', '300', 'click', '2'],
    ]);
});
