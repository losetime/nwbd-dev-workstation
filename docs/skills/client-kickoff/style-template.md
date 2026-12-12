# PPT 样式模板 — 军工技术方案风格

> 从 `input/wx-rwgl/02-同类项目-1.pptx` 提取的样式规范，用于生成 client-kickoff 对接 PPT。

---

## 样式来源

| 属性 | 值 |
|------|------|
| 来源文件 | `input/wx-rwgl/02-同类项目-1.pptx` |
| 项目 | 值班信息管理系统总体设计方案 |
| 投标单位 | 陕西诺维北斗信息科技股份有限公司 |
| 风格定位 | 军工/政企技术方案 — 蓝色主题、专业严谨 |

---

## 页面规格

| 属性 | 值 |
|------|------|
| 尺寸 | 16:9 宽屏 |
| 宽度 | 13.33 英寸 (33.867 cm) |
| 高度 | 7.5 英寸 (19.05 cm) |
| pptxgenjs 参数 | `{ width: 13.33, height: 7.5 }` |

---

## 色彩体系

### 主题色板

| 用途 | 色值 | RGB | 说明 |
|------|------|-----|------|
| 主蓝色 | `3559FF` | rgb(53,89,255) | 标题强调、数字编号、徽章 |
| 浅蓝色 | `2582F3` | rgb(37,130,243) | 副标题强调色 |
| 深蓝色 | `001C96` | rgb(0,28,150) | 封面渐变覆盖层 |
| 章节蓝 | `5F74F1` | rgb(95,116,241) | 章节徽章、装饰线 |
| 深海军蓝 | `2744C0` | rgb(39,68,192) | 尾页渐变背景 |
| 更深蓝 | `152360` | rgb(21,35,96) | 尾页渐变背景 |
| 深色文字 | `181D36` | rgb(24,29,54) | 正文标题文字 |
| 暗色文字 | `44546A` | rgb(68,84,106) | 正文文字 |
| 浅灰色 | `9BA6AD` | rgb(155,166,173) | 副标题/辅助文字 |
| 背景色 | `F8F9FD` | rgb(248,249,253) | 内容页底色 |
| 卡片背景 | `E6EAFF` | rgb(230,234,255) | 章节编号渐变/卡片 |
| 分割线 | `DFE5F7` | rgb(223,229,247) | 装饰线 |
| 卡片底色 | `EAEFF7` | rgb(234,239,247) | 装饰条 |
| 橙色强调 | `ED7D31` | rgb(237,125,49) | 辅助强调色 |
| 白色 | `FFFFFF` | rgb(255,255,255) | 封面/尾页文字 |

---

## 字体体系

| 用途 | 字体 | 字号 | 字重 |
|------|------|------|------|
| 封面主标题 | Microsoft YaHei | 56pt | **Bold** |
| 封面副标题 | Microsoft YaHei | 32pt | Regular |
| 章节页标题 | Microsoft YaHei | 50pt | **Bold** |
| 章节编号 | Microsoft YaHei | 24pt | **Bold** |
| 内容页标题 | Microsoft YaHei | 40pt | **Bold** |
| 正文一级 | Microsoft YaHei | 24pt | Regular |
| 正文二级 | Microsoft YaHei | 20pt | Regular |
| 英文/数字 | Calibri | 跟随正文 | Regular |

---

## 页面类型与布局

### 1. 封面页

```
┌─────────────────────────────────────────────────┐
│ [全屏背景图 + 深蓝渐变覆盖 #001C96]              │
│                                                  │
│  [装饰条 #EAEFF7]                                │
│                                                  │
│  项目名称（56pt Bold 白色）                       │
│  副标题（56pt Bold #2582F3）                      │
│                                                  │
│                                                  │
│  汇报单位 / 日期（24pt 白色）                     │
│                         [Logo/装饰图形]           │
└─────────────────────────────────────────────────┘
```

**关键参数**：
- 背景：渐变覆盖 `001C96`（顶部 10% 透明度 → 底部不透明）
- 项目名：x=0.96, y=1.6, 56pt Bold, 白色, Microsoft YaHei
- 副标题：x=0.96, y=2.8, 32pt Bold, `2582F3`, Microsoft YaHei
- 装饰条：小圆角矩形，`EAEFF7` 色，左侧

### 2. 目录页

```
┌─────────────────────────────────────────────────┐
│ [顶部背景图条]                                   │
│                                                  │
│  目录（大标题）                                   │
│                                                  │
│  ┌─────────┐ ┌─────────┐ ┌─────────┐            │
│  │ 01 章节名│ │ 02 章节名│ │ 03 章节名│            │
│  │ 副标题   │ │ 副标题   │ │ 副标题   │            │
│  └─────────┘ └─────────┘ └─────────┘            │
│                                                  │
│  ┌─────────┐ ┌─────────┐ ┌─────────┐            │
│  │ 04 章节名│ │ 05 章节名│ │ 06 章节名│            │
│  │ 副标题   │ │ 副标题   │ │ 副标题   │            │
│  └─────────┘ └─────────┘ └─────────┘            │
└─────────────────────────────────────────────────┘
```

**关键参数**：
- 卡片：2行×3列或2行×2列
- 卡片编号：`3559FF` 蓝色，Bold
- 卡片标题：`181D36` 深色文字
- 卡片副标题：`9BA6AD` 灰色

### 3. 章节引导页

```
┌─────────────────────────────────────────────────┐
│ [内容页底色 #F8F9FD]                             │
│                                                  │
│  ┌──────────┐                                    │
│  │ 第X部分  │ 章节标题（50pt Bold #181D36）       │
│  └──────────┘                                    │
│     ───────────  （装饰线 #5F74F1 54%透明）      │
│     副标题（24pt #9BA6AD）                       │
│                                                  │
│                              [装饰形状]  大字号  │
└─────────────────────────────────────────────────┘
```

**关键参数**：
- 章节徽章：圆角矩形 `5F74F1` 填充，白色文字 24pt
- 标题：`181D36` 50pt Bold
- 装饰线：`5F74F1` 54%透明度
- 右侧：渐变装饰形状 `A5B4FE` 73%透明

### 4. 内容页

```
┌─────────────────────────────────────────────────┐
│ [内容页底色 #F8F9FD]                             │
│  [底部渐变条 #3559FF 5%→透明]                    │
│                                                  │
│  页面标题（40pt Bold #181D36）                    │
│  ─────────── （分割线）                           │
│                                                  │
│  • 正文内容（24pt #44546A）                       │
│    - 子项（20pt #44546A）                        │
│                                                  │
│  ┌─────────────────────────┐                    │
│  │ 表格/卡片内容           │                    │
│  └─────────────────────────┘                    │
└─────────────────────────────────────────────────┘
```

**关键参数**：
- 背景：`F8F9FD` 纯色 + 底部 `3559FF` 5%渐变条
- 标题：40pt Bold `181D36` Microsoft YaHei
- 正文：24pt Regular `44546A` Microsoft YaHei
- 行距：1.5
- 项目符号：Arial bullet 字符

### 5. 尾页

```
┌─────────────────────────────────────────────────┐
│ [深蓝渐变背景 #2744C0 → #152360                  │
│  + 深色覆盖 #131442 70%透明]                      │
│                                                  │
│                              [Logo]              │
│         ───── ───── （双线装饰）                  │
│                                                  │
│               slogan 文字                         │
│                                                  │
│         ───── ───── （双线装饰）                  │
│                                                  │
│              谢谢！（32pt 白色）                   │
└─────────────────────────────────────────────────┘
```

---

## pptxgenjs 使用要点

### 颜色常量

```javascript
const COLORS = {
  primaryBlue: '3559FF',
  lightBlue: '2582F3',
  darkBlue: '001C96',
  sectionBlue: '5F74F1',
  titleDark: '181D36',
  bodyText: '44546A',
  subtleGray: '9BA6AD',
  bgLight: 'F8F9FD',
  cardBg: 'E6EAFF',
  divider: 'DFE5F7',
  cardBg2: 'EAEFF7',
  navyTop: '2744C0',
  navyBottom: '152360',
  white: 'FFFFFF',
};
```

### 字体常量

```javascript
const FONT = {
  chinese: 'Microsoft YaHei',
  english: 'Calibri',
};
```

### 封面页

```javascript
// 背景渐变
slide.background({ color: COLORS.darkBlue });
// 半透明遮罩
slide.addShape('rect', { x: 0, y: 0, w: '100%', h: '100%', fill: { color: '000000', transparency: 60 } });
// 主标题
slide.addText('项目名称', {
  x: 0.5, y: 2.0, w: 12, h: 1.5,
  fontSize: 56, fontBold: true, color: COLORS.white,
  fontFace: FONT.chinese,
});
// 副标题
slide.addText('首次对接汇报', {
  x: 0.5, y: 3.5, w: 12, h: 1,
  fontSize: 32, fontBold: true, color: COLORS.lightBlue,
  fontFace: FONT.chinese,
});
```

### 内容页

```javascript
// 背景
slide.background({ color: COLORS.bgLight });
// 底部装饰条
slide.addShape('rect', { x: 0, y: 6.5, w: '100%', h: 1, fill: { color: COLORS.primaryBlue, transparency: 95 } });
// 标题
slide.addText('页面标题', {
  x: 0.5, y: 0.3, w: 12, h: 0.8,
  fontSize: 40, fontBold: true, color: COLORS.titleDark,
  fontFace: FONT.chinese,
});
// 分割线
slide.addShape('line', { x: 0.5, y: 1.1, w: 12, h: 0, lineColor: COLORS.sectionBlue, lineWidth: 1 });
// 正文
slide.addText('正文内容', {
  x: 0.5, y: 1.5, w: 12, h: 4.5,
  fontSize: 24, color: COLORS.bodyText,
  fontFace: FONT.chinese,
  margin: [10, 10, 10, 10],
  valign: 'top',
});
```

### 表格

```javascript
slide.addTable(data, {
  x: 0.5, y: 1.5, w: 12,
  colW: [2, 4, 3, 3.5],
  fontSize: 18,
  fontFace: FONT.chinese,
  borderColor: { color: COLORS.divider, pt: 0.5 },
  fill: COLORS.white,
  borderStyle: 'solid',
});
```

---

## 注意事项

1. **字体回退**：Microsoft YaHei 在某些环境可能不可用，回退为 'Microsoft YaHei', 'SimHei', 'Arial'
2. **中文支持**：所有文字必须使用 Microsoft YaHei 字体，英文/数字使用 Calibri
3. **颜色透明度**：pptxgenjs 中透明度用 `transparency: 0-100` 表示（0=不透明，100=全透明）
4. **背景图**：封面和目录页使用背景图，如无法复制原图则用纯色+渐变替代
5. **装饰元素**：优先还原核心视觉元素（徽章、渐变条、圆角卡片），复杂装饰形状可简化
