# Managing Threads

Organize your conversations with threads.

## What is a Thread?

A thread is a conversation session with:
- Message history
- Selected model
- Tool configuration
- Custom title

## Creating Threads

### New Thread
Click **+** or press **Cmd/Ctrl+N** to create a new thread.

### From Sidebar
Right-click in the sidebar and select **New Thread**.

## Thread Sidebar

The sidebar shows all your threads:
- Recent threads at the top
- Grouped by date (Today, Yesterday, Last Week, etc.)
- Search to filter threads

### Thread Actions
Right-click a thread for options:
- **Rename**: Change the title
- **Duplicate**: Copy the thread
- **Delete**: Remove permanently
- **Pin**: Keep at top of list

## Inbox

With several chats and agents at work, the first tab of the sidebar, **Inbox**, gathers what waits for you. It covers your Alma chats, your bots and your [herdr agents](/features/herdr), with one row for each conversation:

- **Needs you**: questions, tools that ask for permission, and agents stopped at a choice. A reply that ends by asking you something counts too, when a tool model is set. A row leaves once you answer, or choose **Don't answer**. The number on the tab counts these.
- **To read**: replies that finished while you were elsewhere. A row leaves once you have read it.

The conversation opens on the right, where you can read and answer it without leaving the inbox. **Open chat** takes you to it. Chats with muted notifications are in the inbox too; they just don't alert you.

[Other computers](/features/herdr#other-computers) you added have their inbox in the same list while they are connected. A row says which computer it is on.

| Key | Action |
|-----|--------|
| `↑` / `↓` | Previous / next |
| `1`–`9` | Pick an answer |
| `Enter` | Send it, and go to the next |
| `E` | Done |
| `H` | Later |
| `U` | Keep unread, or put a read one back |
| `Cmd/Ctrl + Z` | Undo |

What you have read or answered stays at the end of the list for 7 days, folded under **Read**. Open one to read it again. **Put back in Inbox** returns a reply to **To read**.

A question waits for a day. After that its turn is over, and your answer goes to the chat as a new message.

You can also ask in any chat what is waiting for you. The agent reads the inbox with `alma inbox` and tells you; the answers stay yours to give.

To read unread messages in the inbox from the rest of Alma too, set **Settings → General → Clicking an unread message** to **Shows it in the inbox**.

For a reminder once a day, pick a time in **Settings → General → Daily inbox reminder**. Alma then tells you how much is waiting, on the computer or, when you are away from it, on your phone. When nothing is waiting, it stays quiet.

## Thread Settings

Each thread has its own settings:

### Model
Select the default model for this thread. Can be changed during conversation.

When a model can't answer (its quota is used up, the key is refused, the service is down), Alma can go on with another one. An agent added as a provider, such as Claude Code (ACP), can be a backup too. List them under **Settings → Chat → Advanced → Backup models**; they are tried from the top. The thread keeps its own model, and with **Show Token Usage** on, the line under the reply names the model that wrote it.

A model that runs from a provider plugin's own subscription doesn't switch.

### System Prompt
Custom instructions for this thread. Overrides the global system prompt.

### Temperature
Response creativity level (0-2).

### Tools
Configure which tools are available.

## The Personal Agent: a Fresh Chat for a New Topic {#bot-topics}

One long chat with your personal agent piles up old topics. Turn on **Settings → Personal agent → Start a new chat when the topic changes**, and when you bring up something clearly unrelated, it starts a new chat by itself:

- When its answer is done, your message and that answer move to the new chat, and you go on from there.
- The earlier chat goes to Past chats, where you can read it any time.
- Its personality, memory and background tasks stay as they are. While something is unfinished or waits for your reply, it stays where it is.

The desktop app and the phones follow to the new chat and take along what you typed but did not send. **Earlier chat** in the notice takes you straight back. The switch is off by default and covers only the personal agent's main chat.

## Several Chats with One Bot {#bot-chats}

Besides its main chat, each bot you made can have several topics open at once, one for each thing it is on, each with its own context and title:

- **Desktop**: point at the bot's row in the sidebar and click the plus, or right-click it and choose **New topic**. The topics stand under it, and the arrow after its name folds them away.
- **Phones**: hold the bot's face, or the title in one of its chats, and choose **New Topic**. Its open topics are in both menus too.

When something is done, archive its topic: it moves to the bot's Past chats, and the others stay as they are. Topics don't appear in the main chat list. `/new` in a topic starts over that topic alone. Messages from channels and scheduled tasks still go to the main chat, and changing the bot's model in Settings changes it in all its open chats.

## Auto-Titling

Threads are automatically titled based on the first message. You can:
- Edit the title manually
- Regenerate the title
- Disable auto-titling in settings

## Thread Organization

### Pinning
Pin important threads to keep them at the top of your list.

### Folders
Organize threads into folders:
1. Create a folder from the sidebar menu
2. Drag threads into folders
3. Collapse/expand folders

### Archives
Archive old threads to hide them from the main list without deleting.

## Search

### Quick Search
Press **Cmd/Ctrl+K** to open quick search:
- Search thread titles
- Search message content
- Filter by date range

### Advanced Search
Use search operators:
- `in:title` - Search titles only
- `in:messages` - Search message content
- `model:gpt-4` - Filter by model
- `before:2024-01-01` - Date filters

## Export

Export threads for backup or sharing:

### Single Thread
1. Open the thread
2. Click the menu (⋯)
3. Select **Export**
4. Choose format (JSON, Markdown, PDF)

### Bulk Export
1. Go to **Settings** → **Data**
2. Click **Export All Threads**
3. Download the archive

## Import

Import threads from other sources:
1. Click **Import** in the sidebar
2. Select the file
3. Choose merge or replace options

## Sync

Threads sync automatically when:
- Using the same account
- WebSocket connection is active

Sync status is shown in the sidebar footer.

## Deletion

### Delete Thread
Right-click → **Delete** or press **Delete** key.

Deleted threads are moved to trash and permanently deleted after 30 days.

### Recover Thread
Go to **Trash** in the sidebar to recover deleted threads.

### Clear All
**Settings** → **Advanced** → **Clear All Data** removes all threads permanently.

## Tips

1. **Use descriptive titles**: Makes finding threads easier
2. **Pin important threads**: Quick access to frequently used conversations
3. **Archive completed work**: Keep sidebar clean
4. **Regular exports**: Backup important conversations
5. **Use folders**: Group related threads together
