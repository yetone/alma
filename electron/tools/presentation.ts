import fs from 'node:fs/promises';
import path from 'node:path';
import { randomUUID } from 'node:crypto';
import { tool, zodSchema } from 'ai';
import { z } from 'zod';
import { designContractSchema, presentationThemeSchema, slideSchema, storyContractSchema } from '../presentations/schema';
import { createPresentationState, getPresentationStatePath, loadPresentationState, upsertSlide } from '../presentations/store';
import { validatePresentation } from '../presentations/validation';
import { resolvePresentationRenderer, startPresentationRendererInstall } from '../presentations/rendererInstall';
import { renderPresentationOffMainThread } from '../presentations/rendererClient';
import { inspectPresentationTemplate } from '../presentations/templateInspector';
import { findPresentationDesigns } from '../presentations/designCatalog';
import { findPresentationLayouts } from '../presentations/layoutCatalog';
import { findPresentationIcons } from '../presentations/iconCatalog';
import { extractPresentationMaterialOffMainThread } from '../presentations/materialExtractorClient';
import { presentationVisualReviewSchema, reviewRenderedPresentation } from '../presentations/visualReview';
import { getConfiguredVisionModel } from '../vision-model';
import { parseModelString } from '../model-utils';
import { getAIModelByProviderId } from '../ai-model';
import { getWorkspaceRoot, relativeToWorkspace, resolveWorkspacePath } from './utils';
import { tagNativeTool } from './nativeTool';

const createInputSchema = z.object({
    output_path: z.string().min(1).describe('Destination .pptx path, relative to the workspace or absolute'),
    title: z.string().min(1),
    author: z.string().optional(),
    company: z.string().optional(),
    subject: z.string().optional(),
    layout: z.enum(['wide', 'standard']).optional().default('wide'),
    theme: presentationThemeSchema,
    story: storyContractSchema,
    design: designContractSchema,
});

const createOutputSchema = z.object({
    presentation_id: z.string(),
    revision: z.number(),
    state_path: z.string(),
    output_path: z.string(),
    next_action: z.string(),
});

export const presentationCreateTool = tool({
    description:
        'Create a durable presentation project with explicit STORY and DESIGN contracts. Call this before adding slides. The tool checkpoints state so generation can resume after interruption.',
    inputSchema: zodSchema(createInputSchema),
    outputSchema: zodSchema(createOutputSchema),
    execute: async input => {
        const workspaceRoot = getWorkspaceRoot();
        const outputPath = resolveWorkspacePath(input.output_path.endsWith('.pptx') ? input.output_path : `${input.output_path}.pptx`);
        // Fetch the LibreOffice runtime (no longer bundled) while the deck is
        // being authored, so the render/review step at the end of the same turn
        // does not stall on a ~400MB download.
        startPresentationRendererInstall();
        const spec = await createPresentationState({ ...input, workspaceRoot, outputPath });
        return {
            presentation_id: spec.id,
            revision: spec.revision,
            state_path: relativeToWorkspace(getPresentationStatePath(workspaceRoot, spec.id)),
            output_path: relativeToWorkspace(outputPath),
            next_action: 'Add slides one at a time with PresentationUpsertSlide. Each successful call atomically replaces the PPTX.',
        };
    },
});

const upsertInputSchema = z.object({
    presentation_id: z.string().uuid(),
    expected_revision: z.number().int().nonnegative().describe('Revision returned by the previous presentation tool call'),
    slide: slideSchema,
});

const upsertOutputSchema = z.object({
    presentation_id: z.string(),
    slide_id: z.string(),
    slide_count: z.number(),
    revision: z.number(),
    output_path: z.string(),
    warnings: z.array(z.object({ code: z.string(), message: z.string(), slideId: z.string().optional(), elementId: z.string().optional() })),
});

export const presentationUpsertSlideTool = tool({
    description:
        'Add or replace one editable slide in a durable presentation. The complete deck is validated and atomically rewritten after every successful page, so a failure never destroys the last good version.',
    inputSchema: zodSchema(upsertInputSchema),
    outputSchema: zodSchema(upsertOutputSchema),
    execute: async ({ presentation_id, expected_revision, slide }) => {
        const workspaceRoot = getWorkspaceRoot();
        const spec = await upsertSlide({ workspaceRoot, presentationId: presentation_id, expectedRevision: expected_revision, slide });
        const validation = validatePresentation(spec);
        return {
            presentation_id,
            slide_id: slide.id,
            slide_count: spec.slides.length,
            revision: spec.revision,
            output_path: relativeToWorkspace(spec.outputPath),
            warnings: validation.warnings.map(({ code, message, slideId, elementId }) => ({ code, message, slideId, elementId })),
        };
    },
});

const validateInputSchema = z.object({ presentation_id: z.string().uuid() });
const issueSchema = z.object({
    severity: z.enum(['error', 'warning']),
    code: z.string(),
    message: z.string(),
    slideId: z.string().optional(),
    elementId: z.string().optional(),
});

export const presentationValidateTool = tool({
    description:
        'Validate a presentation project for canvas overflow, likely text overflow, collisions, invalid charts/tables, duplicate layouts, and design-contract font sizes before delivery.',
    inputSchema: zodSchema(validateInputSchema),
    outputSchema: zodSchema(
        z.object({
            valid: z.boolean(),
            slide_count: z.number(),
            output_path: z.string(),
            errors: z.array(issueSchema),
            warnings: z.array(issueSchema),
        })
    ),
    execute: async ({ presentation_id }) => {
        const workspaceRoot = getWorkspaceRoot();
        const spec = await loadPresentationState(workspaceRoot, presentation_id);
        const validation = validatePresentation(spec);
        return {
            ...validation,
            slide_count: spec.slides.length,
            output_path: path.relative(workspaceRoot, spec.outputPath) || '.',
        };
    },
});

const renderInputSchema = z.object({
    presentation_id: z.string().uuid(),
    output_dir: z.string().optional().describe('Optional output directory for rendered slide PNGs'),
    width: z.number().int().min(640).max(3840).optional().default(1600),
    height: z.number().int().min(360).max(2160).optional().default(900),
});

export const presentationRenderTool = tool({
    description:
        'Render every slide from the actual PPTX file to PNG using Alma managed LibreOffice runtime (downloaded once on first use). Returns image paths for user delivery or external/manual inspection. For model visual QA use PresentationReview; do not load every rendered slide with Read.',
    inputSchema: zodSchema(renderInputSchema),
    outputSchema: zodSchema(
        z.object({
            presentation_id: z.string(),
            revision: z.number(),
            images: z.array(z.string()),
        })
    ),
    execute: async ({ presentation_id, output_dir, width, height }) => {
        const workspaceRoot = getWorkspaceRoot();
        const spec = await loadPresentationState(workspaceRoot, presentation_id);
        const rendererPath = await resolvePresentationRenderer(process.resourcesPath ?? '', process.defaultApp ? process.cwd() : undefined);
        const outputDir = output_dir
            ? resolveWorkspacePath(output_dir)
            : path.join(workspaceRoot, '.alma', 'presentations', presentation_id, `render-${spec.revision}`);
        const images = await renderPresentationOffMainThread({
            rendererPath,
            presentationPath: spec.outputPath,
            outputDir,
            slideIds: spec.slides.map(slide => slide.id),
            width,
            height,
        });
        return { presentation_id, revision: spec.revision, images: images.map(relativeToWorkspace) };
    },
});

const reviewInputSchema = z.object({
    presentation_id: z.string().uuid(),
    width: z.number().int().min(1280).max(3840).optional().default(1600),
    height: z.number().int().min(720).max(2160).optional().default(900),
});

export const presentationReviewTool = tool({
    description:
        'Render the current PPTX revision and have the configured vision model perform a strict, structured visual production review. The review fails closed when a slide is omitted or has a major issue. Use the returned element IDs and repairs to revise slides, then review again until passed is true.',
    inputSchema: zodSchema(reviewInputSchema),
    outputSchema: zodSchema(
        z.object({
            presentation_id: z.string(),
            revision: z.number(),
            passed: z.boolean(),
            report_path: z.string(),
            images: z.array(z.string()),
            review: presentationVisualReviewSchema,
            next_action: z.string(),
        })
    ),
    execute: async ({ presentation_id, width, height }) => {
        const workspaceRoot = getWorkspaceRoot();
        const spec = await loadPresentationState(workspaceRoot, presentation_id);
        const configuredModel = getConfiguredVisionModel();
        if (!configuredModel) {
            throw new Error(
                'Presentation visual review requires a dedicated vision model. Enable Vision Model in Alma settings and select a vision-capable model; Alma will not pretend the rendered slides were inspected.'
            );
        }
        const parsedModel = parseModelString(configuredModel);
        if (!parsedModel) throw new Error(`Invalid configured vision model: ${configuredModel}`);
        const visionModel = await getAIModelByProviderId(parsedModel.providerId, parsedModel.modelId);
        if (!visionModel) throw new Error(`Configured vision model is unavailable: ${configuredModel}`);

        const rendererPath = await resolvePresentationRenderer(process.resourcesPath ?? '', process.defaultApp ? process.cwd() : undefined);
        const reviewDir = path.join(path.dirname(getPresentationStatePath(workspaceRoot, presentation_id)), `review-${spec.revision}`);
        const imageDir = path.join(reviewDir, 'slides');
        const images = await renderPresentationOffMainThread({
            rendererPath,
            presentationPath: spec.outputPath,
            outputDir: imageDir,
            slideIds: spec.slides.map(slide => slide.id),
            width,
            height,
        });
        const review = await reviewRenderedPresentation({
            model: visionModel,
            modelName: configuredModel,
            presentation: spec,
            imagePaths: images,
        });
        await fs.mkdir(reviewDir, { recursive: true });
        const reportPath = path.join(reviewDir, 'visual-review.json');
        const temporaryReportPath = `${reportPath}.${randomUUID()}.tmp`;
        await fs.writeFile(temporaryReportPath, `${JSON.stringify(review, null, 2)}\n`, 'utf8');
        await fs.rename(temporaryReportPath, reportPath);
        return {
            presentation_id,
            revision: spec.revision,
            passed: review.passed,
            report_path: relativeToWorkspace(reportPath),
            images: images.map(relativeToWorkspace),
            review,
            next_action: review.passed
                ? 'The rendered PPTX revision passed visual production review.'
                : 'Repair every blocker and major issue with PresentationUpsertSlide, then run PresentationValidate and PresentationReview again.',
        };
    },
});

const inspectTemplateInputSchema = z.object({
    file_path: z.string().min(1).describe('Existing .pptx file to inspect as a content source or visual template'),
});

export const presentationInspectTemplateTool = tool({
    description:
        'Inspect an existing PPTX template without altering it. Returns exact slide dimensions, theme colors, major/minor fonts, slide count, and layout names for the STORY and DESIGN contracts.',
    inputSchema: zodSchema(inspectTemplateInputSchema),
    outputSchema: zodSchema(
        z.object({
            file_path: z.string(),
            slide_count: z.number(),
            width_inches: z.number().optional(),
            height_inches: z.number().optional(),
            head_font_face: z.string().optional(),
            body_font_face: z.string().optional(),
            colors: z.record(z.string(), z.string()),
            layouts: z.array(z.string()),
        })
    ),
    execute: async ({ file_path }) => {
        const resolved = resolveWorkspacePath(file_path);
        const inspection = await inspectPresentationTemplate(resolved);
        return {
            file_path: relativeToWorkspace(resolved),
            slide_count: inspection.slideCount,
            width_inches: inspection.widthInches,
            height_inches: inspection.heightInches,
            head_font_face: inspection.headFontFace,
            body_font_face: inspection.bodyFontFace,
            colors: inspection.colors,
            layouts: inspection.layouts,
        };
    },
});

const extractMaterialInputSchema = z.object({
    file_path: z.string().min(1).describe('Existing PPTX, DOCX, XLSX, PDF, text, Markdown, CSV, or JSON source to extract once'),
    preview_characters_per_slide: z.number().int().min(100).max(3_000).optional().default(800),
});

export const presentationExtractMaterialTool = tool({
    description:
        'Extract source material from PPTX, DOCX, XLSX, PDF, text, Markdown, CSV, or JSON exactly once into a durable, content-addressed cache. Preserves page or section text plus available notes, images, tables, and chart data. Returns bounded previews plus a complete JSON manifest path for selective reading.',
    inputSchema: zodSchema(extractMaterialInputSchema),
    outputSchema: zodSchema(
        z.object({
            file_path: z.string(),
            source_sha256: z.string(),
            cache_hit: z.boolean(),
            manifest_path: z.string(),
            slide_count: z.number(),
            image_count: z.number(),
            chart_count: z.number(),
            table_count: z.number(),
            slides: z.array(
                z.object({
                    number: z.number(),
                    title: z.string(),
                    text_preview: z.string(),
                    notes_preview: z.string(),
                    image_paths: z.array(z.string()),
                    chart_count: z.number(),
                    table_count: z.number(),
                    preview_truncated: z.boolean(),
                })
            ),
        })
    ),
    execute: async ({ file_path, preview_characters_per_slide }) => {
        const workspaceRoot = getWorkspaceRoot();
        const resolved = resolveWorkspacePath(file_path);
        const extraction = await extractPresentationMaterialOffMainThread({
            filePath: resolved,
            outputRoot: path.join(workspaceRoot, '.alma', 'presentation-materials'),
        });
        const slides = extraction.manifest.slides.map(slide => {
            const text = slide.text.join('\n');
            const notes = slide.speakerNotes.join('\n');
            return {
                number: slide.number,
                title: slide.text[0] ?? '',
                text_preview: text.slice(0, preview_characters_per_slide),
                notes_preview: notes.slice(0, preview_characters_per_slide),
                image_paths: slide.images.map(image => relativeToWorkspace(image.extractedPath)),
                chart_count: slide.charts.length,
                table_count: slide.tables.length,
                preview_truncated: text.length > preview_characters_per_slide || notes.length > preview_characters_per_slide,
            };
        });
        return {
            file_path: relativeToWorkspace(resolved),
            source_sha256: extraction.manifest.sourceSha256,
            cache_hit: extraction.cacheHit,
            manifest_path: relativeToWorkspace(extraction.manifestPath),
            slide_count: extraction.manifest.slideCount,
            image_count: extraction.manifest.slides.reduce((total, slide) => total + slide.images.length, 0),
            chart_count: extraction.manifest.slides.reduce((total, slide) => total + slide.charts.length, 0),
            table_count: extraction.manifest.slides.reduce((total, slide) => total + slide.tables.length, 0),
            slides,
        };
    },
});

const listDesignsInputSchema = z.object({
    query: z.string().optional().default('').describe('Audience, topic, industry, and desired tone'),
    limit: z.number().int().min(1).max(8).optional().default(4),
});

export const presentationListDesignsTool = tool({
    description:
        'Find presentation design contracts by topic and tone. Returns distinct visual directions with exact theme and typography values; use this before creating a deck when the user did not provide a template or brand.',
    inputSchema: zodSchema(listDesignsInputSchema),
    outputSchema: zodSchema(
        z.object({
            designs: z.array(
                z.object({
                    id: z.string(),
                    name: z.string(),
                    description: z.string(),
                    theme: presentationThemeSchema,
                    design: designContractSchema,
                })
            ),
        })
    ),
    execute: async ({ query, limit }) => ({
        designs: findPresentationDesigns(query, limit).map(({ id, name, description, theme, design }) => ({ id, name, description, theme, design })),
    }),
});

const listLayoutsInputSchema = z.object({
    query: z.string().optional().default('').describe('The slide message, content type, or desired composition'),
    role: z.enum(['hero', 'supporting', 'data', 'transition', 'summary']).optional(),
    layout: z.enum(['wide', 'standard']).optional().default('wide'),
    limit: z.number().int().min(1).max(10).optional().default(6),
});

const layoutZoneSchema = z.object({
    id: z.string(),
    purpose: z.enum(['title', 'subtitle', 'body', 'image', 'chart', 'table', 'metric', 'quote', 'process', 'footer']),
    x: z.number(),
    y: z.number(),
    w: z.number(),
    h: z.number(),
    recommendedFontSize: z.tuple([z.number(), z.number()]).optional(),
});

export const presentationListLayoutsTool = tool({
    description:
        'Find proven slide composition contracts for a specific message and role. Returns exact editable zones in inches plus composition rules. Use before authoring slides so adjacent pages have deliberate visual rhythm.',
    inputSchema: zodSchema(listLayoutsInputSchema),
    outputSchema: zodSchema(
        z.object({
            canvas: z.object({ width: z.number(), height: z.number(), unit: z.literal('inches') }),
            layouts: z.array(
                z.object({
                    id: z.string(),
                    name: z.string(),
                    description: z.string(),
                    roles: z.array(z.enum(['hero', 'supporting', 'data', 'transition', 'summary'])),
                    visualWeight: z.enum(['light', 'medium', 'heavy']),
                    zones: z.array(layoutZoneSchema),
                    rules: z.array(z.string()),
                })
            ),
        })
    ),
    execute: async ({ query, role, layout, limit }) => ({
        canvas: { width: layout === 'standard' ? 10 : 13.333, height: 7.5, unit: 'inches' as const },
        layouts: findPresentationLayouts({ query, role, canvas: layout, limit }).map(({ id, name, description, roles, visualWeight, zones, rules }) => ({
            id,
            name,
            description,
            roles,
            visualWeight,
            zones,
            rules,
        })),
    }),
});

const listIconsInputSchema = z.object({
    query: z.string().optional().default('').describe('Icon concept, for example analytics, security, arrow, user, or rocket'),
    limit: z.number().int().min(1).max(50).optional().default(24),
});

export const presentationListIconsTool = tool({
    description:
        'Search Alma bundled Lucide icon catalog for vector icons that remain sharp in PowerPoint. Use returned names in editable presentation icon elements; no network request is made.',
    inputSchema: zodSchema(listIconsInputSchema),
    outputSchema: zodSchema(
        z.object({
            icons: z.array(z.object({ name: z.string(), keywords: z.array(z.string()) })),
        })
    ),
    execute: async ({ query, limit }) => ({ icons: findPresentationIcons(query, limit) }),
});

// go-bridge(turns): native_presentation.go (the other Presentation* tools stay in Node).
tagNativeTool(presentationListDesignsTool, 'PresentationListDesigns');
tagNativeTool(presentationListLayoutsTool, 'PresentationListLayouts');
tagNativeTool(presentationListIconsTool, 'PresentationListIcons');
// server-go/internal/presentations/validate.go
tagNativeTool(presentationValidateTool, 'PresentationValidate');
