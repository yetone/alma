import { randomUUID } from 'node:crypto';
import { tool, zodSchema } from 'ai';
import { z } from 'zod';
import { resolveWorkspacePath, relativeToWorkspace } from './utils';
import { wfsReadTextFileForEdit, wfsWriteFile, assertWorkspaceFileExists as assertFileExists } from '../remote/workspaceFs';
import { withFileLock } from './fileLock';

const notebookEditInputSchema = z.object({
    notebook_path: z.string(),
    new_source: z.string(),
    cell_id: z.string().optional(),
    cell_type: z.enum(['code', 'markdown']).optional(),
    edit_mode: z.enum(['replace', 'insert', 'delete']).optional().default('replace'),
});

const notebookEditOutputSchema = z.object({
    notebook_path: z.string(),
    edit_mode: z.enum(['replace', 'insert', 'delete']),
    cell_id: z.string().optional(),
    total_cells: z.number(),
    message: z.string(),
});

type NotebookCell = {
    id?: string;
    cell_type: 'code' | 'markdown';
    source: string[];
    metadata?: Record<string, unknown>;
    outputs?: unknown[];
    execution_count?: number | null;
};

type NotebookFile = {
    cells: NotebookCell[];
    [key: string]: unknown;
};

const toNotebookSource = (source: string): string[] => {
    const normalized = source.replace(/\r\n/g, '\n');
    if (normalized.length === 0) {
        return [''];
    }
    const lines = normalized.split('\n');
    return lines.map((line, idx) => (idx === lines.length - 1 ? line : `${line}\n`));
};

const findCellIndex = (cells: NotebookCell[], id?: string) => {
    if (!id) return 0;
    return cells.findIndex(cell => cell.id === id);
};

export const notebookEditTool = tool({
    description: 'Modify Jupyter notebook cells (insert, replace, delete).',
    inputSchema: zodSchema(notebookEditInputSchema),
    outputSchema: zodSchema(notebookEditOutputSchema),
    execute: async ({ notebook_path, new_source, cell_id, cell_type, edit_mode = 'replace' }) => {
        const resolved = resolveWorkspacePath(notebook_path);
        return withFileLock(resolved, async () => {
            await assertFileExists(resolved);
            const raw = await wfsReadTextFileForEdit(resolved);
            let notebook: NotebookFile;
            try {
                notebook = JSON.parse(raw) as NotebookFile;
            } catch (error) {
                throw new Error(`Failed to parse notebook JSON: ${(error as Error).message}`);
            }
            if (!Array.isArray(notebook.cells)) {
                throw new Error('Invalid notebook format: missing cells array.');
            }

            const cells = notebook.cells;
            const targetIndex = findCellIndex(cells, cell_id);
            if ((edit_mode === 'replace' || edit_mode === 'delete') && (targetIndex === -1 || typeof cells[targetIndex] === 'undefined')) {
                throw new Error(`Cell ${cell_id ?? '0'} not found.`);
            }

            let effectiveCellId = cell_id;
            switch (edit_mode) {
                case 'replace': {
                    const cell = cells[targetIndex];
                    if (!cell) {
                        throw new Error(`Cell ${cell_id ?? '0'} not found.`);
                    }
                    cell.source = toNotebookSource(new_source);
                    if (!cell.id) {
                        cell.id = randomUUID();
                    }
                    effectiveCellId = cell.id;
                    break;
                }
                case 'insert': {
                    const type = cell_type ?? 'code';
                    const newCell: NotebookCell = {
                        id: randomUUID(),
                        cell_type: type,
                        source: toNotebookSource(new_source),
                        metadata: {},
                    };
                    if (type === 'code') {
                        newCell.outputs = [];
                        newCell.execution_count = null;
                    }
                    const insertAfter = cell_id ? targetIndex : cells.length - 1;
                    if (insertAfter === -1 || insertAfter >= cells.length) {
                        cells.push(newCell);
                    } else {
                        cells.splice(insertAfter + 1, 0, newCell);
                    }
                    effectiveCellId = newCell.id;
                    break;
                }
                case 'delete': {
                    if (targetIndex === -1 || typeof cells[targetIndex] === 'undefined') {
                        throw new Error(`Cell ${cell_id ?? '0'} not found.`);
                    }
                    const [removed] = cells.splice(targetIndex, 1);
                    effectiveCellId = removed?.id;
                    break;
                }
                default:
                    throw new Error(`Unsupported edit mode: ${edit_mode}`);
            }

            await wfsWriteFile(resolved, `${JSON.stringify(notebook, null, 2)}\n`);
            return {
                notebook_path: relativeToWorkspace(resolved),
                edit_mode,
                cell_id: effectiveCellId,
                total_cells: notebook.cells.length,
                message: 'Notebook updated.',
            };
        });
    },
});
