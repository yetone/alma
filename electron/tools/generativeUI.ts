/**
 * Generative UI tools - Allow AI models to render interactive visualizations
 * inline in chat messages.
 *
 * 1:1 reference from OpenGenerativeUI's tool/component pattern.
 *
 * These tools have no side effects - they simply return their input as output.
 * The frontend detects tool calls with these names and renders the corresponding
 * React components (WidgetRenderer, PieChart, BarChart) instead of the default
 * tool call block.
 */

import { tool, zodSchema } from 'ai';
import { z } from 'zod';
import { getGuidelines, AVAILABLE_MODULES } from './generativeUIGuidelines';
import { tagNativeTool } from './nativeTool';

// ─── widgetReadme ─────────────────────────────────────────────────────
const widgetReadmeInputSchema = z.object({
    modules: z
        .array(z.enum(AVAILABLE_MODULES as unknown as [string, ...string[]]))
        .describe('Which design guideline modules to load. Pick all that fit the use case: art, mockup, interactive, chart, diagram.'),
});

export const widgetReadmeTool = tool({
    description:
        'Return design guidelines (CSS patterns, theme variables, typography, layout rules) for widgetRenderer. Call once before your first widgetRenderer call; do not mention this call to the user.',
    inputSchema: zodSchema(widgetReadmeInputSchema),
    execute: async ({ modules }) => {
        return { guidelines: getGuidelines(modules) };
    },
});

// ─── widgetRenderer ───────────────────────────────────────────────────
const widgetRendererInputSchema = z.object({
    title: z.string().describe('Short title for the visualization, e.g. "Binary Search" or "Load Balancer Architecture"'),
    description: z.string().describe('One-sentence explanation of what this visualization demonstrates'),
    html: z
        .string()
        .describe(
            'Self-contained HTML fragment (no DOCTYPE/html/head/body tags). Style inline or with <style>. ' +
                'The widget renders inside the app with the SAME theme. Use these CSS variables for seamless look: ' +
                'Colors: var(--foreground), var(--background), var(--muted), var(--muted-foreground), ' +
                'var(--primary), var(--primary-foreground), var(--secondary), var(--secondary-foreground), ' +
                'var(--border), var(--card), var(--card-foreground), var(--destructive), var(--accent), var(--input), var(--ring). ' +
                'Charts: var(--chart-1) through var(--chart-5). ' +
                'Layout: var(--radius) for border-radius, var(--font-sans), var(--font-mono). ' +
                'Pre-styled elements: button, input, select, textarea, table, code, pre, .card, .badge, .badge.primary, hr. ' +
                'CDN libraries allowed: cdnjs.cloudflare.com, esm.sh, cdn.jsdelivr.net, unpkg.com. ' +
                'Scripts run ONLY after streaming completes, so interactive controls work correctly.'
        ),
});

const widgetRendererOutputSchema = z.object({
    rendered: z.boolean().describe('Whether the widget was rendered'),
});

export const widgetRendererTool = tool({
    description:
        'Render an interactive HTML/SVG visualization in the chat (sandboxed iframe with theme CSS variables). Use for diagrams, flowcharts, algorithms, simulations, plots, or dashboards, and prefer over describing visuals in text. Call widgetReadme once before your first widgetRenderer call.',
    inputSchema: zodSchema(widgetRendererInputSchema),
    outputSchema: zodSchema(widgetRendererOutputSchema),
    execute: async () => {
        // No-op: the frontend renders the widget from the tool input
        return { rendered: true };
    },
});

// ─── pieChart ─────────────────────────────────────────────────────────
const pieChartInputSchema = z.object({
    title: z.string().describe('Chart title'),
    description: z.string().describe('Brief description or subtitle'),
    data: z
        .array(
            z.object({
                label: z.string().describe('Category label'),
                value: z.number().describe('Numeric value'),
            })
        )
        .describe('Data points for the pie chart'),
});

const pieChartOutputSchema = z.object({
    rendered: z.boolean().describe('Whether the chart was rendered'),
});

export const pieChartTool = tool({
    description:
        'Display an interactive pie chart in the chat for proportions or part-of-whole shares. Pass `title`, `description`, and `data` points with `label` and numeric `value`.',
    inputSchema: zodSchema(pieChartInputSchema),
    outputSchema: zodSchema(pieChartOutputSchema),
    execute: async () => {
        return { rendered: true };
    },
});

// ─── barChart ─────────────────────────────────────────────────────────
const barChartInputSchema = z.object({
    title: z.string().describe('Chart title'),
    description: z.string().describe('Brief description or subtitle'),
    data: z
        .array(
            z.object({
                label: z.string().describe('Category label'),
                value: z.number().describe('Numeric value'),
            })
        )
        .describe('Data points for the bar chart'),
});

const barChartOutputSchema = z.object({
    rendered: z.boolean().describe('Whether the chart was rendered'),
});

export const barChartTool = tool({
    description:
        'Display an interactive bar chart in the chat to compare quantities, categories, or rankings. Pass `title`, `description`, and `data` points with `label` and numeric `value`.',
    inputSchema: zodSchema(barChartInputSchema),
    outputSchema: zodSchema(barChartOutputSchema),
    execute: async () => {
        return { rendered: true };
    },
});

// go-bridge(turns): the Go turn runs these itself (server-go/internal/turns/genui.go).
tagNativeTool(widgetReadmeTool, 'widgetReadme');
tagNativeTool(widgetRendererTool, 'widgetRenderer');
tagNativeTool(pieChartTool, 'pieChart');
tagNativeTool(barChartTool, 'barChart');
