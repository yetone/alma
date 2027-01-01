# UI API Guide

The UI API provides plugins with ways to interact with users through notifications, dialogs, status bar items, and more.

## Overview

```typescript
interface UIAPI {
    // Notifications
    showNotification(message: string, options?: NotificationOptions): void;
    showError(message: string): void;
    showWarning(message: string): void;

    // Dialogs
    showQuickPick<T>(items: QuickPickItem<T>[], options?: QuickPickOptions): Promise<T | undefined>;
    showInputBox(options?: InputBoxOptions): Promise<string | undefined>;
    showConfirmDialog(message: string, options?: ConfirmOptions): Promise<boolean>;

    // Progress
    withProgress<T>(options: ProgressOptions, task: ProgressTask<T>): Promise<T>;

    // Status Bar
    createStatusBarItem(options: StatusBarItemOptions): StatusBarItem;

    // Toolbar buttons and panels
    createToolbarButton(options: ToolbarButtonOptions): ToolbarButton;
    createPanel(options: PluginPanelOptions): PluginPanel;

    // Theme
    readonly theme: {
        current: Theme;
        onChange: Event<Theme>;
    };
}
```

---

## Notifications

Show brief messages to users.

### Basic Notifications

```typescript
const { ui } = context;

// Simple notification
ui.showNotification('Operation completed!');

// With type
ui.showNotification('File saved', { type: 'success' });
ui.showNotification('Check your settings', { type: 'info' });
ui.showWarning('Disk space is low');
ui.showError('Failed to connect');
```

### Notification Options

```typescript
interface NotificationOptions {
    type?: 'info' | 'success' | 'warning' | 'error';
    duration?: number;  // Milliseconds (0 = persistent)
    action?: {
        label: string;
        callback: () => void;
    };
}
```

### With Action Button

```typescript
ui.showNotification('Update available!', {
    type: 'info',
    duration: 0,  // Persistent until dismissed
    action: {
        label: 'Install',
        callback: () => {
            installUpdate();
        },
    },
});
```

### Custom Duration

```typescript
// Show for 10 seconds
ui.showNotification('Long message', { duration: 10000 });

// Show until dismissed
ui.showNotification('Important notice', { duration: 0 });
```

---

## Dialogs

### Quick Pick (Selection Dialog)

Let users choose from a list of options.

```typescript
interface QuickPickItem<T = string> {
    label: string;
    description?: string;
    detail?: string;
    value: T;
}

interface QuickPickOptions {
    title?: string;
    placeholder?: string;
    canSelectMany?: boolean;
}
```

**Example: Simple Selection**

```typescript
const model = await ui.showQuickPick([
    { label: 'Claude 3 Opus', value: 'claude-3-opus' },
    { label: 'Claude 3 Sonnet', value: 'claude-3-sonnet' },
    { label: 'GPT-4', value: 'gpt-4' },
], {
    title: 'Select a Model',
    placeholder: 'Choose an AI model',
});

if (model) {
    logger.info(`Selected: ${model}`);
}
```

**Example: Rich Items**

```typescript
const action = await ui.showQuickPick([
    {
        label: 'Export as PDF',
        description: 'Download conversation',
        detail: 'Exports the current thread as a formatted PDF document',
        value: 'export-pdf',
    },
    {
        label: 'Share Link',
        description: 'Create shareable link',
        detail: 'Generate a public link that others can view',
        value: 'share-link',
    },
    {
        label: 'Archive Thread',
        description: 'Move to archive',
        detail: 'Hides the thread from the main list',
        value: 'archive',
    },
]);
```

**Example: Multi-Select**

```typescript
const features = await ui.showQuickPick([
    { label: 'Syntax Highlighting', value: 'syntax' },
    { label: 'Auto-complete', value: 'autocomplete' },
    { label: 'Error Detection', value: 'errors' },
], {
    title: 'Enable Features',
    canSelectMany: true,
});

if (features) {
    logger.info(`Enabled: ${features.join(', ')}`);
}
```

---

### Input Box

Get text input from users.

```typescript
interface InputBoxOptions {
    title?: string;
    prompt?: string;
    placeholder?: string;
    value?: string;
    password?: boolean;
    validateInput?: (value: string) => string | undefined;
}
```

**Example: Simple Input**

```typescript
const name = await ui.showInputBox({
    title: 'Enter Name',
    prompt: 'What should we call you?',
    placeholder: 'Your name',
});

if (name) {
    ui.showNotification(`Hello, ${name}!`);
}
```

**Example: With Default Value**

```typescript
const timeout = await ui.showInputBox({
    title: 'Request Timeout',
    prompt: 'Enter timeout in seconds',
    value: '30',  // Pre-filled value
});
```

**Example: Password Input**

```typescript
const apiKey = await ui.showInputBox({
    title: 'API Key',
    prompt: 'Enter your API key',
    password: true,  // Masked input
});

if (apiKey) {
    await storage.secrets.set('apiKey', apiKey);
}
```

**Example: With Validation**

```typescript
const port = await ui.showInputBox({
    title: 'Server Port',
    prompt: 'Enter a port number (1024-65535)',
    value: '3000',
    validateInput: (value) => {
        const num = parseInt(value, 10);
        if (isNaN(num)) {
            return 'Must be a number';
        }
        if (num < 1024 || num > 65535) {
            return 'Port must be between 1024 and 65535';
        }
        return undefined;  // Valid
    },
});
```

---

### Confirm Dialog

Get yes/no confirmation from users.

```typescript
interface ConfirmOptions {
    title?: string;
    confirmLabel?: string;
    cancelLabel?: string;
    type?: 'info' | 'warning' | 'danger';
}
```

**Example: Simple Confirm**

```typescript
const confirmed = await ui.showConfirmDialog('Delete this thread?');

if (confirmed) {
    await deleteThread(threadId);
}
```

**Example: Warning Dialog**

```typescript
const confirmed = await ui.showConfirmDialog(
    'This will permanently delete all messages. Continue?',
    {
        title: 'Clear History',
        type: 'warning',
        confirmLabel: 'Delete All',
        cancelLabel: 'Keep',
    }
);
```

**Example: Danger Dialog**

```typescript
const confirmed = await ui.showConfirmDialog(
    'This action cannot be undone. Your account and all data will be permanently deleted.',
    {
        title: 'Delete Account',
        type: 'danger',
        confirmLabel: 'Delete Forever',
    }
);
```

---

## Progress Indicator

Show progress for long-running operations.

```typescript
interface ProgressOptions {
    title: string;
    cancellable?: boolean;
}

interface ProgressReport {
    increment?: number;  // Percentage increase
    message?: string;    // Status message
}

type ProgressTask<T> = (
    progress: { report: (value: ProgressReport) => void },
    token: { isCancellationRequested: boolean }
) => Promise<T>;
```

**Example: Indeterminate Progress**

```typescript
const result = await ui.withProgress(
    { title: 'Processing...' },
    async (progress) => {
        progress.report({ message: 'Connecting...' });
        await connect();

        progress.report({ message: 'Downloading...' });
        const data = await download();

        progress.report({ message: 'Parsing...' });
        return parse(data);
    }
);
```

**Example: Determinate Progress**

```typescript
const results = await ui.withProgress(
    { title: 'Processing Files' },
    async (progress) => {
        const files = await getFiles();
        const results = [];

        for (let i = 0; i < files.length; i++) {
            progress.report({
                increment: 100 / files.length,
                message: `Processing ${files[i].name}...`,
            });

            results.push(await processFile(files[i]));
        }

        return results;
    }
);
```

**Example: Cancellable Progress**

```typescript
try {
    const result = await ui.withProgress(
        {
            title: 'Uploading Files',
            cancellable: true,
        },
        async (progress, token) => {
            for (const file of files) {
                // Check for cancellation
                if (token.isCancellationRequested) {
                    throw new Error('Upload cancelled');
                }

                progress.report({ message: `Uploading ${file.name}...` });
                await upload(file);
            }
        }
    );
} catch (error) {
    if (error.message === 'Upload cancelled') {
        ui.showNotification('Upload cancelled', { type: 'info' });
    } else {
        ui.showError(`Upload failed: ${error.message}`);
    }
}
```

---

## Status Bar

Add persistent items to the application status bar.

```typescript
interface StatusBarItemOptions {
    id: string;
    alignment: 'left' | 'right';
    priority?: number;  // Higher = closer to edge
}

interface StatusBarItem extends Disposable {
    text: string;
    color?: string; // Text color: #RGB or #RRGGBB
    icon?: string;  // SVG markup, drawn before the text
    tooltip?: string;
    command?: string;
    show(): void;
    hide(): void;
}
```

**Example: Simple Status Item**

```typescript
const statusItem = ui.createStatusBarItem({
    id: 'my-plugin-status',
    alignment: 'right',
    priority: 100,
});

statusItem.text = 'Ready';
statusItem.color = '#00FF41';
statusItem.tooltip = 'My Plugin is active';
statusItem.show();

// Update later
statusItem.text = 'Processing...';
statusItem.color = undefined; // Restore the theme's text color

// Clean up when done
statusItem.dispose();
```

Changing `color` updates visible text immediately. An omitted or invalid color uses the theme. Icons keep their theme color.

The Web UI shows status text and its color in read-only mode. Toolbar buttons and click commands are available on desktop.

**Example: With Command**

```typescript
// Register a command first
commands.register('myPlugin.showStats', () => {
    ui.showNotification('Stats: 100 tokens used');
});

// Create status item that triggers the command
const statusItem = ui.createStatusBarItem({
    id: 'token-counter',
    alignment: 'right',
});

statusItem.text = 'Tokens: 100';
statusItem.tooltip = 'Click for details';
statusItem.command = 'myPlugin.showStats';
statusItem.show();
```

**Example: Real-time Updates**

```typescript
const statusItem = ui.createStatusBarItem({
    id: 'live-counter',
    alignment: 'right',
});

let count = 0;

events.on('chat.message.didReceive', (input) => {
    if (input.response.usage) {
        count += input.response.usage.totalTokens;
        statusItem.text = `Tokens: ${count.toLocaleString()}`;
        statusItem.tooltip = [
            `Prompt: ${input.response.usage.promptTokens}`,
            `Completion: ${input.response.usage.completionTokens}`,
        ].join('\n');
    }
});

statusItem.text = 'Tokens: 0';
statusItem.show();
```

---

## Toolbar Buttons

Add an icon button to the composer's toolbar, beside Alma's own. It shows as soon as it is created, in every conversation (not on the new-chat page).

```typescript
interface ToolbarButtonOptions {
    id: string;
    icon: string;       // SVG markup; currentColor follows the theme
    tooltip: string;    // What it does
    onClick?: (event: { threadId?: string }) => unknown;
    command?: string;   // Or a command to run; onClick wins when both are given
    priority?: number;  // Higher comes first
}

interface ToolbarButton extends Disposable {
    icon: string;
    tooltip: string;
    show(): void;
    hide(): void;
}
```

**Example: A Button That Counts Messages**

```typescript
const icon = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
    <path d="M4 6h16M4 12h16M4 18h10"/>
</svg>`;

const button = ui.createToolbarButton({
    id: 'count',
    icon,
    tooltip: 'Count messages',
    onClick: async ({ threadId }) => {
        if (!threadId) return;
        const messages = await chat.getMessages(threadId);
        ui.showNotification(`${messages.length} messages here`);
    },
});
```

The icon has to be SVG markup. An emoji, a file path or an icon's name throws an error.

Toolbar buttons and panels need Alma Desktop 0.4.2985 or later.

---

## Panels

A panel is a page of your own, in a tab of the dock beside the conversation. You write its HTML; it talks to your plugin through messages.

```typescript
interface PluginPanelOptions {
    id: string;
    title: string;  // The tab's name
    icon?: string;  // SVG markup
    html?: string;  // A full document, or a fragment that goes in the body
}

interface PluginPanel extends Disposable {
    title: string;
    icon?: string;
    html: string;   // Setting it loads the page again
    show(): void;
    hide(): void;
    toggle(): void; // Show it, or close it when it is the one on screen
    postMessage(message: unknown): boolean;  // false when no app is connected
    onMessage(handler: (message: any) => unknown): Disposable;
}
```

In the page, `window.alma` is the other end:

```typescript
alma.postMessage(message: unknown): void;
alma.onMessage(handler: (message: any) => void): { dispose(): void };
```

**Example: Notes Opened From a Button**

```typescript
const page = `
<style>
    li { border-bottom: 1px solid var(--alma-border); padding: 6px 0; }
</style>
<input id="text" placeholder="New note">
<ul id="list"></ul>
<script>
    const text = document.getElementById('text');
    const list = document.getElementById('list');
    text.addEventListener('keydown', (e) => {
        if (e.key !== 'Enter' || !text.value) return;
        alma.postMessage({ type: 'add', text: text.value });
        text.value = '';
    });
    alma.onMessage((notes) => {
        list.replaceChildren(...notes.map((note) => {
            const li = document.createElement('li');
            li.textContent = note;
            return li;
        }));
    });
    alma.postMessage({ type: 'ready' });
</script>`;

const panel = ui.createPanel({ id: 'notes', title: 'Notes', icon, html: page });

panel.onMessage(async (message) => {
    const notes = await storage.local.get('notes', []);
    if (message.type === 'add') {
        notes.push(message.text);
        await storage.local.set('notes', notes);
    }
    panel.postMessage(notes);
});

const button = ui.createToolbarButton({
    id: 'notes',
    icon,
    tooltip: 'Notes',
    onClick: () => panel.toggle(),
});
```

**Good to know**

- **Ask for state when the page loads**, as `ready` does above. The same panel can be open in two windows, and its page can load more than once. `panel.postMessage` reaches every page that is open.
- **Keep state in the plugin.** The page has no `localStorage`; use `storage`.
- **Update with messages.** Setting `html` loads the page again and loses what was typed in it. Keep the HTML small (on Windows a page can't be larger than about 2 MB) and send large data with `postMessage`.
- **Messages are JSON.** Up to 1000 wait for a page that is still loading.
- **Colours follow the theme** through CSS variables: `--alma-background`, `--alma-foreground`, `--alma-card`, `--alma-muted`, `--alma-muted-foreground`, `--alma-primary`, `--alma-primary-foreground`, `--alma-accent`, `--alma-border` and `--alma-destructive`. The page starts with Alma's background, text colour and font; your own styles win over them.
- **Links open in the browser**, not in the panel.
- **Fetch in the plugin, not in the page.** The page's origin is `null`, which most sites refuse.
- A panel needs a conversation to sit beside. On the new-chat page, `show()` tells the user to open one first.
- Panels show in Alma Desktop, not on phones.

---

## Theme API

Access and react to theme changes.

```typescript
interface Theme {
    id: string;
    name: string;
    type: 'dark' | 'light';
}
```

**Example: Get Current Theme**

```typescript
const { ui, logger } = context;

const currentTheme = ui.theme.current;
logger.info(`Current theme: ${currentTheme.name} (${currentTheme.type})`);

if (currentTheme.type === 'dark') {
    // Adjust for dark mode
}
```

**Example: React to Theme Changes**

```typescript
const disposable = ui.theme.onChange((theme) => {
    logger.info(`Theme changed to: ${theme.name}`);

    if (theme.type === 'dark') {
        statusItem.text = '🌙 Dark Mode';
    } else {
        statusItem.text = '☀️ Light Mode';
    }
});
```

---

## Best Practices

### 1. Keep Messages Concise

```typescript
// Good
ui.showNotification('File saved');

// Avoid
ui.showNotification('The file has been successfully saved to the disk. You can now close the editor.');
```

### 2. Use Appropriate Notification Types

```typescript
ui.showNotification('Connected', { type: 'success' });  // Positive outcomes
ui.showNotification('Processing', { type: 'info' });     // Informational
ui.showWarning('Disk space low');                        // Warnings
ui.showError('Connection failed');                       // Errors only
```

### 3. Provide Escape Hatches

Always allow users to cancel or dismiss:

```typescript
// Input can be cancelled with ESC
const input = await ui.showInputBox({ ... });
if (!input) return;  // User cancelled

// Confirm dialogs have cancel option
const confirmed = await ui.showConfirmDialog('Continue?');
if (!confirmed) return;
```

### 4. Clean Up What You Add

```typescript
export async function activate(context) {
    const statusItem = ui.createStatusBarItem({ ... });
    statusItem.show();

    return {
        dispose: () => {
            statusItem.dispose();  // Always clean up
        },
    };
}
```

### 5. Use Progress for Long Operations

```typescript
// Bad: No feedback
await longOperation();

// Good: Shows progress
await ui.withProgress(
    { title: 'Processing...', cancellable: true },
    async (progress, token) => {
        await longOperation();
    }
);
```
