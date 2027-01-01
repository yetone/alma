// More folders: a project (electron/projectFolders.ts) or a herdr workspace
// (electron/herdr/workspace-dirs.ts) may span folders besides its own — a
// backend and a frontend repo, a shared library. The agent works in the main
// folder and is handed these too (--add-dir). Paths are on the computer, so
// they are typed. Desktop: pj_folders.go, hds_folders.go.

package me.yetone.alma.threads

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.launch
import me.yetone.alma.design.*
import me.yetone.alma.support.ErrorText
import me.yetone.alma.support.Haptics

/** [dirs] and the folder still in the field, which a Save or Create takes
 *  as if it had been added (desktop hdsDirsWithTyped). */
internal fun foldersWithTyped(dirs: List<String>, typed: String): List<String> {
    val t = typed.trim()
    return if (t.isEmpty() || t in dirs) dirs else dirs + t
}

/** The folders, each with a remove button, over a field that adds one.
 *  Rows for an [IosSection]. */
@Composable
internal fun FolderListEditor(
    dirs: List<String>,
    setDirs: (List<String>) -> Unit,
    typed: String,
    setTyped: (String) -> Unit,
    enabled: Boolean = true,
) {
    fun add() {
        val next = foldersWithTyped(dirs, typed)
        if (next != dirs) Haptics.selection()
        setDirs(next)
        setTyped("")
    }
    val mono = IosFont.body.monospaced
    for (d in dirs) {
        key(d) {
            IosRow(separatorInset = 48.dp) {
                Sym("folder", IosFont.body, Sys.secondaryLabel)
                Spacer(Modifier.width(12.dp))
                T(d, mono, Theme.Text.primary, Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.StartEllipsis)
                Spacer(Modifier.width(8.dp))
                Box(
                    Modifier.size(32.dp).pressable(enabled = enabled) {
                        Haptics.selection()
                        setDirs(dirs - d)
                    },
                    contentAlignment = Alignment.Center,
                ) { Sym("xmark.circle.fill", IosFont.body, Sys.tertiaryLabel, contentDescription = "Remove") }
            }
        }
    }
    IosRow(separator = false) {
        Sym("plus", IosFont.body, if (typed.isBlank()) Sys.tertiaryLabel else Theme.accent)
        Spacer(Modifier.width(12.dp))
        val style = mono.copy(color = Theme.Text.primary)
        BasicTextField(
            typed, setTyped, Modifier.weight(1f),
            enabled = enabled,
            textStyle = style,
            singleLine = true,
            cursorBrush = SolidColor(Theme.accent),
            keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.None, autoCorrectEnabled = false, imeAction = ImeAction.Done),
            keyboardActions = KeyboardActions(onDone = { add() }),
            decorationBox = { inner ->
                Box {
                    if (typed.isEmpty()) T("Add folder", IosFont.body, Sys.tertiaryLabel, maxLines = 1)
                    inner()
                }
            },
        )
        if (typed.isNotBlank()) {
            Spacer(Modifier.width(8.dp))
            NavTextButton("Add", enabled = enabled) { add() }
        }
    }
}

/** The More Folders sheet of a project or a herdr workspace, titled with
 *  its [name]. [save] sends the list and answers with the one kept. */
@Composable
internal fun MoreFoldersSheet(
    name: String,
    initial: List<String>,
    onDismiss: () -> Unit,
    save: suspend (List<String>) -> Unit,
) {
    val scope = rememberCoroutineScope()
    var dirs by remember { mutableStateOf(initial) }
    var typed by remember { mutableStateOf("") }
    var saving by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    val next = foldersWithTyped(dirs, typed)

    fun submit() {
        if (saving) return
        saving = true
        error = null
        scope.launch {
            try {
                save(next)
                Haptics.notify(Haptics.Notify.Success)
                onDismiss()
            } catch (e: kotlinx.coroutines.CancellationException) {
                throw e
            } catch (e: Throwable) {
                Haptics.notify(Haptics.Notify.Error)
                error = ErrorText.of(e, e.toString())
            } finally {
                saving = false
            }
        }
    }

    IosSheet({ if (!saving) onDismiss() }, background = Theme.Surface.grouped, medium = true) {
        NavBar(
            title = { NavTitle(name, verbatim = true) },
            leading = { NavTextButton("Cancel", enabled = !saving) { onDismiss() } },
            trailing = {
                if (saving) Box(Modifier.size(44.dp), contentAlignment = Alignment.Center) { Spinner() }
                else NavTextButton("Save", enabled = next != initial, weight = FontWeight.SemiBold) { submit() }
            },
        )
        Column(Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(top = 8.dp).iosBottomSafeArea().imePadding()) {
            IosSection(header = "More folders") {
                FolderListEditor(dirs, { dirs = it; error = null }, typed, { typed = it; error = null }, enabled = !saving)
            }
            error?.let { e ->
                IosSection {
                    IosRow(separator = false) { T(e, IosFont.body, Theme.Text.destructive) }
                }
            }
        }
    }
}
