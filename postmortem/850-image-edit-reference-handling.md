# Postmortem: 图片编辑引用与多图参数修复

## 事故概述

| 属性 | 值 |
|------|-----|
| **事故 ID** | PM-850 |
| **严重级别** | P1 - 高优先级（核心功能异常，导致图片编辑结果错误或请求失败） |
| **影响范围** | 所有使用图片编辑能力的用户，特别是：1）上传多张参考图进行编辑的用户；2）对上一轮已生成图片继续发起“继续修改/提高清晰度/换背景”等跟进编辑的用户 |
| **发生时间** | 2026-06-06 |
| **持续时间** | 约 12 分钟 |
| **修复 Commits** | 2 个 |

## 事故描述

本次事故发生在图片生成/编辑链路中，集中表现为两类问题：

1. **多图编辑请求失败**：当用户在图片编辑场景中提供多张参考图时，服务端向 OpenAI `/images/edits` 接口构造 multipart/form-data 请求时，重复使用了裸字段名 `image`。该接口在多图场景下要求使用 `image[]` 数组字段语法，否则会返回 `400 duplicate_parameter` 错误，导致请求直接失败。
2. **连续编辑错误退化为“重新生成”**：图片编辑请求的参考图提取逻辑仅检查当前最后一条用户消息中的图片附件。如果用户发起的是典型跟进指令，例如“再高清一点”“把背景换成白色”“保留构图但改成夜景”，而当前消息本身并未重新附图，则系统无法识别这是一次“基于已有图片的编辑”。结果会携带纯文本 prompt 落入 `/images/generations` 路径，生成与上下文无关的新图，而不是对上一张图进行编辑。

从用户角度看，这两个问题分别表现为：**多图编辑直接报错失败**，以及**连续图片修改得到一张完全不相关的新图**。这类问题虽然未造成数据安全风险，但直接损害了图片编辑功能的可用性和结果正确性，属于影响核心用户路径的 P1 事故。

## 时间线

| 时间 | 事件 | Commit |
|------|------|--------|
| 2026-06-06 17:57:54 +0800 | 修复多图编辑 multipart 字段名，使用 `image[]` 数组语法 | `9eefaf44` |
| 2026-06-06 18:09:42 +0800 | 修复连续编辑场景，当前消息无图时回退使用历史图片作为编辑引用 | `3a30ab22` |

## 根因分析

### 核心问题：图片编辑请求构造对上游 API 协议和对话式编辑语义理解不完整

本次事故并非单点编码失误，而是由两个设计层面的缺陷叠加导致：

- **协议层缺陷**：服务端对 `/images/edits` 的 multipart 参数规范处理不完整，未区分单图与多图情况下字段名的差异。
- **语义层缺陷**：图片编辑的“引用图来源”被错误地简化为“仅来自当前用户消息”，没有考虑真实对话中大量存在的“基于上一轮结果继续编辑”的行为模式。

这说明实现时对图片编辑场景的建模偏向“单轮提交式表单”，而不是“多轮上下文驱动式编辑”。

---

### 问题 1: 多张参考图上传时使用了错误的 multipart 字段名

**文件**: `electron/server.ts`

**问题**：  
在构造 `/images/edits` 请求时，代码对每张参考图都调用 `formData.append('image', ...)`。这在单图场景下可以工作，但在多图场景下，OpenAI 接口不接受重复的裸 `image` 参数，而要求采用 `image[]` 的数组字段名。由于服务端没有根据图片数量切换字段名，多图编辑请求会被上游接口判定为重复参数并返回 `400 duplicate_parameter`。

```typescript
// 问题代码
referenceImages.forEach((dataUrl, i) => {
    const commaIdx = dataUrl.indexOf(',');
    const meta = commaIdx > 0 ? dataUrl.slice(0, commaIdx) : '';
    const b64 = commaIdx > 0 ? dataUrl.slice(commaIdx + 1) : dataUrl;
    const mimeMatch = meta.match(/^data:([^;]+);base64$/i);
    const mediaType = mimeMatch?.[1] || 'image/png';
    const ext = mediaType.split('/')[1] || 'png';
    const blob = new Blob([Buffer.from(b64, 'base64')], { type: mediaType });
    formData.append('image', blob, `reference-${i}.${ext}`);
});
```

**修复**：  
修复方案是在请求构造阶段显式判断参考图数量：

- 当 `referenceImages.length > 1` 时，字段名使用 `image[]`
- 当只有 1 张图时，继续使用 `image`，以兼容现有代理或中间层行为

这样既满足 OpenAI 多图编辑接口要求，也避免破坏单图路径的兼容性。

```typescript
// 修复代码
// OpenAI requires `image[]` array syntax when sending multiple
// images; repeating a bare `image` field returns 400
// "Duplicate parameter: 'image'". Keep `image` for the
// single-image case for proxy compatibility.
const imageField = referenceImages.length > 1 ? 'image[]' : 'image';
referenceImages.forEach((dataUrl, i) => {
    const commaIdx = dataUrl.indexOf(',');
    const meta = commaIdx > 0 ? dataUrl.slice(0, commaIdx) : '';
    const b64 = commaIdx > 0 ? dataUrl.slice(commaIdx + 1) : dataUrl;
    const mimeMatch = meta.match(/^data:([^;]+);base64$/i);
    const mediaType = mimeMatch?.[1] || 'image/png';
    const ext = mediaType.split('/')[1] || 'png';
    const blob = new Blob([Buffer.from(b64, 'base64')], { type: mediaType });
    formData.append(imageField, blob, `reference-${i}.${ext}`);
});
```

**根因深挖**：  
该问题说明实现时默认假设“multipart 相同字段可自然表示数组”，但实际上不同上游 API 对数组参数的约定并不一致。有些接口接受重复键名，有些要求显式 `[]`，还有些要求 JSON 编码。缺乏对目标接口契约的精确适配，是导致该问题的根本原因。

---

### 问题 2: 图片编辑引用仅从当前用户消息提取，忽略历史上下文

**文件**: `electron/server.ts`

**问题**：  
在 `handleImageGenerationRequest` 中，参考图提取逻辑只读取 `lastUserMsg?.parts`。这意味着只有“当前用户消息显式重新上传图片”时，系统才会把请求识别为图片编辑。若用户是在上一轮图片结果基础上继续修改，而当前消息仅包含文本指令，则 `referenceImages` 为空，系统无法进入正确的编辑路径。

```typescript
// 问题代码
// Extract reference images from the user message as base64 data URLs
const referenceImages: string[] = [];
if (lastUserMsg?.parts) {
    for (const part of lastUserMsg.parts) {
        if (part.type === 'file' && (part as any).mediaType?.startsWith('image/')) {
            const url = (part as any).url as string;
            const mediaType = (part as any).mediaType || 'image/png';
```

**修复**：  
修复将“提取图片”逻辑抽象为 `collectImagesFromParts`，并增加历史回退策略：

1. 先尝试从当前最后一条用户消息提取图片。
2. 如果当前消息没有图片，则从 `messages` 历史中倒序扫描。
3. 找到最近一条包含图片的消息后，使用其中的图片作为编辑引用。
4. 同时输出日志，标记本次请求使用了历史消息中的引用图。

这样可以覆盖真实使用中最常见的连续编辑流程，尤其是“对助手刚生成的图片继续修改”的场景。

```typescript
// 修复代码
// Extract reference images from a message's parts as base64 data URLs
const referenceImages: string[] = [];
const collectImagesFromParts = (parts: UIMessage['parts'] | undefined): void => {
    if (!parts) return;
    for (const part of parts) {
        if (part.type === 'file' && (part as any).mediaType?.startsWith('image/')) {
            const url = (part as any).url as string;
            const mediaType = (part as any).mediaType || 'image/png';
```

```typescript
// 修复代码
collectImagesFromParts(lastUserMsg?.parts);

// If the current message has no images, fall back to the most recent
// message in history that contains one (usually the assistant's last
// generated image). This makes follow-ups like "再高清一点" /
// "change the background" edit the previous image via /images/edits
// instead of generating an unrelated image from the bare prompt text.
if (referenceImages.length === 0) {
    for (let i = messages.length - 1; i >= 0; i--) {
        const msg = messages[i];
        if (msg === lastUserMsg) continue;
        collectImagesFromParts(msg.parts);
        if (referenceImages.length > 0) {
            console.log(
                `[ImageGeneration] No images in current message; using ${referenceImages.length} reference image(s) from prior ${msg.role} message`
            );
            break;
        }
    }
}
```

**根因深挖**：  
这个问题的根本原因在于系统把“图片编辑”建模成了一个**当前请求自包含**的操作，而没有把它视作**会话连续状态上的增量修改**。对于聊天式图片产品，用户的自然预期是：

- “这张图再清晰一点”
- “把人物衣服改成红色”
- “保留构图，换成夜景”

这些指令本质上都是对最近图片结果的二次编辑，而非一次新的无参考生成。代码只从 `lastUserMsg` 取图，说明设计层面对对话式图像工作流的理解不足，导致系统行为与用户心智模型明显偏离。

---

### 问题 3: 编辑/生成路由判定过度依赖“当前消息是否带图”

**文件**: `electron/server.ts`

**问题**：  
从提交说明可以推断，原有逻辑中当当前消息无法提取到图片时，请求会“落入 `/images/generations` with bare prompt text”。这说明编辑与生成路径的路由决策过度依赖当前消息载荷，而不是整体上下文。结果是在 follow-up 编辑场景中，系统虽然有足够历史信息判定用户意图，却仍执行了错误的接口路径。

这一问题没有在 diff 中以完整条件分支直接展示，但从修复逻辑和 commit message 可以明确其影响链路：

- 当前消息无图
- `referenceImages` 为空
- 未识别为编辑
- 退化到 `/images/generations`
- 输出与历史图无关的新图

**修复**：  
通过引入“历史消息引用图回退”，系统在当前消息无图时仍可以构造 `referenceImages`，从而维持 `/images/edits` 路径所需上下文，避免错误退化为重新生成。

```typescript
// 修复代码
if (referenceImages.length === 0) {
    for (let i = messages.length - 1; i >= 0; i--) {
        const msg = messages[i];
        if (msg === lastUserMsg) continue;
        collectImagesFromParts(msg.parts);
        if (referenceImages.length > 0) {
            console.log(
                `[ImageGeneration] No images in current message; using ${referenceImages.length} reference image(s) from prior ${msg.role} message`
            );
            break;
        }
    }
}
```

**根因深挖**：  
本质上，这是“意图识别信号过窄”的问题。图片编辑路由不能只依赖“当前消息是否携带二进制图片”，还应考虑：

- 最近历史中是否存在图片输出
- 当前文本是否表现为明显的编辑意图
- 用户是否处于连续图片工作流中

当前修复先解决了最直接的引用图来源问题，但更长期看，图片编辑意图识别仍应从“消息附件检测”升级到“上下文语义判定”。

## 复现步骤

### 场景 1：多图编辑失败

1. 打开应用，进入图片编辑能力可用的对话。
2. 在一次请求中附加两张或以上参考图片。
3. 输入编辑指令，例如“结合这两张图的风格生成新版本”。
4. 发送请求。
5. 观察结果：
   - 服务端调用 `/images/edits`
   - multipart 中重复传入裸字段 `image`
   - 上游接口返回 `400 duplicate_parameter`
   - 用户看到编辑失败

### 场景 2：连续编辑生成了无关新图

1. 先生成一张图片，或让助手返回一张图片结果。
2. 不重新上传图片，直接继续发送跟进指令，例如：
   - “再高清一点”
   - “背景改成白色”
   - “保留人物姿势，改成赛博朋克风格”
3. 发送请求。
4. 观察结果：
   - 当前消息无图片，系统未提取到 `referenceImages`
   - 请求退化到 `/images/generations`
   - 返回一张仅根据文本 prompt 新生成的图片
   - 结果与上一张图缺乏连续性

## 修复方案

### 1. 按上游协议区分单图与多图字段名

对于 multipart 图片编辑请求，不能假设重复字段天然等价于数组。应基于目标 API 文档明确处理：

```typescript
const imageField = referenceImages.length > 1 ? 'image[]' : 'image';
formData.append(imageField, blob, filename);
```

这样能同时满足：
- 单图编辑兼容性
- 多图编辑正确性

### 2. 将引用图提取能力从“当前消息”扩展到“会话历史”

将图片提取逻辑抽成通用函数，并在当前消息没有图片时回溯历史消息：

```typescript
const collectImagesFromParts = (parts: UIMessage['parts'] | undefined): void => {
    if (!parts) return;
    for (const part of parts) {
        if (part.type === 'file' && (part as any).mediaType?.startsWith('image/')) {
            // collect image
        }
    }
};
```

```typescript
collectImagesFromParts(lastUserMsg?.parts);
if (referenceImages.length === 0) {
    for (let i = messages.length - 1; i >= 0; i--) {
        const msg = messages[i];
        if (msg === lastUserMsg) continue;
        collectImagesFromParts(msg.parts);
        if (referenceImages.length > 0) break;
    }
}
```

### 3. 保持编辑链路的上下文连续性

对聊天式图片产品而言，是否走编辑接口不应只看“本轮有没有新上传图片”，而应优先维持用户最近一次图片结果的连续编辑能力。当前修复通过历史回退解决了最常见场景，是一次重要的行为校准。

## 修复事故的 Commits

| Commit | 描述 |
|--------|------|
| `9eefaf44` | fix(image-gen): use image[] array syntax for multi-image edits |
| `3a30ab22` | fix(image-gen): fall back to history images as edit references |

## 用户影响

| 影响类型 | 严重程度 | 描述 |
|---------|---------|------|
| **多图编辑失败** | 高 | 用户上传多张参考图进行编辑时，请求被上游接口以 `400 duplicate_parameter` 拒绝 |
| **连续编辑结果错误** | 高 | 用户对上一轮图片继续修改时，系统错误走到 `/images/generations`，生成不相关新图 |
| **工作流中断** | 中 | 用户无法顺畅完成“生成 → 微调 → 再修改”的典型图片创作流程 |
| **结果不可预期** | 中 | 同样的编辑指令在“是否重新附图”条件下表现完全不同，破坏产品一致性 |
| **用户困惑与信任下降** | 中 | 用户会误以为模型无法理解“继续修改上一张图”的语义，降低对图片编辑能力的信任 |

## 经验教训

### 1. 外部 API 协议兼容不能依赖经验推断

multipart/form-data 中数组字段的表达方式在不同服务间并不统一。重复键名、`[]` 后缀、JSON 包装都可能存在差异。如果仅根据常识实现，而不严格对照目标接口契约，就容易在边界场景下失败。

**行动项**: 为所有第三方图片接口建立“请求契约清单”，明确字段名、数组表达、单/多值差异，并纳入代码评审检查项。

### 2. 对话式图片编辑必须以“上下文连续性”为核心设计原则

用户在聊天界面中发起图片编辑，天然预期系统记住最近一张图并基于它继续修改。把引用图限定为“当前消息上传的图片”，虽然实现简单，但与真实用户行为不匹配。

**行动项**: 为图片生成/编辑链路补充“最近图引用策略”设计文档，并在相关函数中统一实现历史回退逻辑。

### 3. 路由判定应基于意图与上下文，而非单一输入信号

“当前消息是否带图”只是一个低层输入特征，不应成为区分“编辑”与“生成”的唯一依据。更稳健的做法是综合消息历史、最近图片输出、用户文本意图等信号进行判定。

**行动项**: 设计并实现统一的 image generation/edit intent resolver，避免各处以局部条件做分叉判断。

## 预防措施

### 短期
- [ ] 为 `/images/edits` 增加单图、多图 multipart 请求单元测试，验证 `image` 与 `image[]` 行为
- [ ] 增加集成测试：覆盖“上一轮生成图片后，下一轮仅文本继续编辑”的场景
- [ ] 在图片请求日志中增加关键判定信息：参考图数量、引用来源（当前消息/历史消息）、目标接口路径
- [ ] 对 `handleImageGenerationRequest` 增加异常监控，统计 `/images/edits` 的 4xx 错误占比

### 长期
- [ ] 重构图片请求判定逻辑，建立统一的“生成/编辑意图解析器”
- [ ] 为图片会话引入显式“最近可编辑图片引用”状态，而不是每次从消息附件临时推断
- [ ] 建立针对第三方 API 变更的契约测试，防止字段格式或上传协议差异再次引入回归
- [ ] 将聊天式图片工作流纳入端到端测试矩阵，覆盖单图编辑、多图编辑、连续编辑、助手图再编辑等关键路径

## 相关文档

- `electron/server.ts` - 图片生成与编辑请求入口、参考图提取逻辑、`/images/edits` multipart 请求构造逻辑