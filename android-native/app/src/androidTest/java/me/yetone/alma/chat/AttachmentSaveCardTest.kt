package me.yetone.alma.chat

import android.app.Activity
import android.content.Intent
import android.net.Uri
import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.longClick
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.StandardTestDispatcher
import me.yetone.alma.design.ProvideGlass
import me.yetone.alma.design.pressable
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File

/**
 * Verifies attachment card single-tap stays unchanged while long-press opens
 * "Save to Device" without also triggering the enclosing message row menu.
 */
@RunWith(AndroidJUnit4::class)
class AttachmentSaveCardTest {
    @OptIn(ExperimentalTestApi::class, ExperimentalCoroutinesApi::class)
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>(StandardTestDispatcher())

    @After fun tearDown() = ChildLongPress.reset()

    @Test fun singleTapOpensAndLongPressShowsSaveMenuWithoutParentMenu() {
        var tapped = 0
        var parentMenu = 0
        rule.setContent {
            ProvideGlass {
                Column(
                    Modifier
                        .fillMaxSize()
                        .padding(top = 80.dp, start = 16.dp, end = 16.dp)
                        .longPressMenu { parentMenu++ },
                ) {
                    val saver = rememberAttachmentSaver(
                        key = "file-1",
                        fileName = "report.pdf",
                        mediaType = "application/pdf",
                        fetch = { File(rule.activity.cacheDir, "report.pdf") },
                    )
                    Box {
                        FileChip(
                            "report.pdf",
                            "application/pdf",
                            Modifier
                                .testTag("attachment.card")
                                .claimChildLongPress()
                                .pressable(onLongClick = { saver.openMenu() }) { tapped++ },
                        )
                        AttachmentSaveMenu(saver)
                    }
                    Box(Modifier.fillMaxWidth().height(120.dp).testTag("parent.area"))
                }
            }
        }
        rule.waitForIdle()

        // Single tap opens as before; no save menu and no parent menu.
        rule.onNodeWithTag("attachment.card").performClick()
        rule.waitForIdle()
        assertEquals(1, tapped)
        assertEquals(0, parentMenu)
        assertTrue(rule.onAllNodesWithText(AttachmentSave.ACTION_LABEL).fetchSemanticsNodes().isEmpty())

        // Long press on the card opens "Save to Device" without firing tap or parent menu.
        rule.onNodeWithTag("attachment.card").performTouchInput { longClick() }
        rule.waitForIdle()
        rule.onNodeWithText(AttachmentSave.ACTION_LABEL).assertIsDisplayed()
        assertEquals(1, tapped)
        assertEquals(0, parentMenu)
    }

    @Test fun createDocumentContractBuildsIntentAndParsesCancel() {
        val contract = CreateDocumentContract()
        val intent = contract.createIntent(rule.activity, SaveDocumentRequest("report.pdf", "application/pdf"))
        assertEquals(Intent.ACTION_CREATE_DOCUMENT, intent.action)
        assertTrue(intent.hasCategory(Intent.CATEGORY_OPENABLE))
        assertEquals("application/pdf", intent.type)
        assertEquals("report.pdf", intent.getStringExtra(Intent.EXTRA_TITLE))

        val uri = Uri.parse("content://com.android.externalstorage.documents/document/primary%3Areport.pdf")
        assertEquals(uri, contract.parseResult(Activity.RESULT_OK, Intent().setData(uri)))
        assertNull(contract.parseResult(Activity.RESULT_CANCELED, Intent().setData(uri)))
        assertFalse(AttachmentSave.errorMessage(SecurityException("denied")).isBlank())
    }
}
