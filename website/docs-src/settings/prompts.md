# Prompts Settings

Create and manage system prompts for your conversations.

## What Are Prompts?

Prompts are reusable system instructions that you can apply to conversations. They help set context, personality, or specific instructions for the AI.

## Creating a Prompt

1. Click the **Add** button
2. Enter a name (alphanumeric, hyphens, underscores only)
3. Write the prompt content
4. Click **Save**

### Prompt Name

The name is used as an identifier. Use only:
- Letters (a-z, A-Z)
- Numbers (0-9)
- Hyphens (-)
- Underscores (_)

Example: `code-reviewer`, `translator_zh`, `creative-writer`

### Prompt Content

Write the system instructions for the AI. This can include:
- Role definition ("You are a helpful assistant...")
- Behavior guidelines
- Output format requirements
- Domain-specific knowledge

## Using Prompts

Reference a prompt in your conversation by typing:

```
/prompts:prompt-name
```

For example, if you have a prompt named `code-reviewer`:

```
/prompts:code-reviewer
```

### Blanks

Write `{{name}}` in a prompt's content for each part that changes from one use to the next:

```
Squash-merge PR {{repo}} {{number}}
```

When you pick the prompt, the desktop app selects the first blank and lists every blank above the message:

- Type to fill in the selected blank.
- Press **Tab** to go to the next blank, or **Shift+Tab** to go back.
- Press **Backspace** or **Delete** on a selected blank, or click its **×**, to skip it. A skipped blank is removed from the message.

A blank that you neither fill in nor skip is sent as written.

## Managing Prompts

### Editing

1. Click the edit (pencil) icon on a prompt
2. Modify the name or content
3. Click **Save**

### Deleting

1. Click the delete (trash) icon
2. Confirm the deletion

### Reordering

Drag prompts by the grip handle (⋮⋮) to change their order.

## Tips

- Keep prompt names short and descriptive
- Write clear, specific instructions
- Test prompts in different contexts
- Create prompts for common use cases you encounter frequently
