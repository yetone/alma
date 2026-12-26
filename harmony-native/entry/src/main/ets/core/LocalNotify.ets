import { Want, WantAgent, wantAgent } from '@kit.AbilityKit';
import { notificationManager } from '@kit.NotificationKit';
import { Store } from './Store';

export class LocalNotify {
  static readonly askedKey: string = 'notifications.asked';

  static wasAsked(): boolean {
    return Store.kv.get(LocalNotify.askedKey) === '1';
  }

  static markAsked(): void {
    Store.kv.set(LocalNotify.askedKey, '1');
  }

  static idFor(threadId: string): number {
    let hash = 5381;
    for (let i = 0; i < threadId.length; i++) {
      hash = ((hash * 33) + threadId.charCodeAt(i)) >>> 0;
    }
    return (hash % 1000000000) + 100;
  }

  static async enabled(): Promise<boolean> {
    try {
      return await notificationManager.isNotificationEnabled();
    } catch (e) {
      return false;
    }
  }

  static async requestPermission(): Promise<boolean> {
    const ctx = Store.context;
    if (ctx === null) {
      return false;
    }
    try {
      if (await notificationManager.isNotificationEnabled()) {
        return true;
      }
      await notificationManager.requestEnableNotification(ctx);
      return await notificationManager.isNotificationEnabled();
    } catch (e) {
      return false;
    }
  }

  static async openSettings(): Promise<void> {
    const ctx = Store.context;
    if (ctx === null) {
      return;
    }
    try {
      await notificationManager.openNotificationSettings(ctx);
    } catch (e) {
    }
  }

  static async publishReply(threadId: string, title: string, body: string, failed: boolean): Promise<void> {
    const ctx = Store.context;
    if (ctx === null || threadId.length === 0) {
      return;
    }
    try {
      if (!(await notificationManager.isNotificationEnabled())) {
        return;
      }
      try {
        await notificationManager.addSlot(notificationManager.SlotType.SOCIAL_COMMUNICATION);
      } catch (e) {
      }
      const want: Want = {
        bundleName: ctx.abilityInfo.bundleName,
        abilityName: 'EntryAbility',
        parameters: { 'threadId': threadId }
      };
      const info: wantAgent.WantAgentInfo = {
        wants: [want],
        actionType: wantAgent.OperationType.START_ABILITY,
        requestCode: LocalNotify.idFor(threadId),
        actionFlags: [wantAgent.WantAgentFlags.UPDATE_PRESENT_FLAG]
      };
      const agent: WantAgent = await wantAgent.getWantAgent(info);
      const safeTitle = title.trim().length > 0 ? title.trim() : 'Alma';
      const safeBody = body.trim().length > 0 ? body.trim() : (failed ? 'Generation failed' : 'Reply ready');
      const content: notificationManager.NotificationContent = {
        notificationContentType: notificationManager.ContentType.NOTIFICATION_CONTENT_BASIC_TEXT,
        normal: {
          title: safeTitle,
          text: safeBody
        }
      };
      const request: notificationManager.NotificationRequest = {
        id: LocalNotify.idFor(threadId),
        content: content,
        notificationSlotType: notificationManager.SlotType.SOCIAL_COMMUNICATION,
        wantAgent: agent,
        tapDismissed: true
      };
      await notificationManager.publish(request);
    } catch (e) {
    }
  }

  static async cancel(threadId: string): Promise<void> {
    if (threadId.length === 0) {
      return;
    }
    try {
      await notificationManager.cancel(LocalNotify.idFor(threadId));
    } catch (e) {
    }
  }
}
