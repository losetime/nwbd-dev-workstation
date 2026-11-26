-- 0038 M4 回归用例（golden tasks）与评测执行
--
-- 评测用例是固定输入 + 预期；执行由 runner 认领，结果写 eval_run。
-- 评测不占用 task/run，避免把回归数据混进生产执行指标。
-- task_artifact.meta 保存生成时用到的知识引用，复核时按同一编号核对。

ALTER TABLE task_artifact ADD COLUMN meta JSONB NOT NULL DEFAULT '{}'::jsonb;

CREATE TABLE eval_case (
    id           VARCHAR(26) PRIMARY KEY,
    name         VARCHAR(120) NOT NULL UNIQUE,
    kind         VARCHAR(32) NOT NULL,
    description  TEXT NOT NULL DEFAULT '',
    input        JSONB NOT NULL DEFAULT '{}'::jsonb,
    expectations JSONB NOT NULL DEFAULT '{}'::jsonb,
    enabled      BOOLEAN NOT NULL DEFAULT true,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (kind IN ('weekly_report', 'review'))
);

CREATE TABLE eval_run (
    id                VARCHAR(26) PRIMARY KEY,
    case_id           VARCHAR(26) NOT NULL REFERENCES eval_case (id) ON DELETE CASCADE,
    status            VARCHAR(16) NOT NULL DEFAULT '待执行',
    score             INTEGER NOT NULL DEFAULT 0,
    checks            JSONB NOT NULL DEFAULT '[]'::jsonb,
    output            TEXT NOT NULL DEFAULT '',
    detail            VARCHAR(1000) NOT NULL DEFAULT '',
    prompt_tokens     INTEGER NOT NULL DEFAULT 0,
    completion_tokens INTEGER NOT NULL DEFAULT 0,
    cost_usd          NUMERIC(12,6) NOT NULL DEFAULT 0,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    started_at        TIMESTAMPTZ,
    finished_at       TIMESTAMPTZ,
    CHECK (status IN ('待执行', '执行中', '通过', '失败', '错误'))
);

CREATE INDEX ix_eval_run_case ON eval_run (case_id, created_at DESC);
CREATE INDEX ix_eval_run_status ON eval_run (status, created_at);

-- 用例 1：周报生成，检查章节、引用、关键事实和不编造。
INSERT INTO eval_case (id, name, kind, description, input, expectations) VALUES
('01M8EVALCASE0000000000001', '周报 · 标准项目', 'weekly_report', '固定项目数据，检查七个章节、关键事实、资料引用，且不得虚报完成率。',
$json${"context":"## 项目\n- 名称：滨江园区能耗监测平台\n- 编号：NW-2026-018\n- 类型：合同实施\n- 当前阶段：需求分析\n- 状态：进行中\n- 项目经理：冯占忠\n- 计划：2026-11-01 ~ 2027-03-31\n\n## 里程碑\n- 项目策划｜已完成｜计划完成 2026-11-14｜实际完成 2026-11-14\n- 需求分析｜进行中｜计划完成 2026-12-05｜实际完成 —\n\n## 任务\n- 需求对接｜需求分析｜负责人 冯占忠｜计划 2026-11-18 ~ 2026-11-24｜状态 已完成\n- 需求规格说明书｜需求分析｜负责人 冯占忠｜计划 2026-11-25 ~ 2026-12-02｜状态 进行中\n\n## 风险\n- 现场设备型号未确定｜中｜跟进中｜目标 2026-12-01\n\n## 本周工时\n- 本周（2026-11-23 ~ 2026-11-29）项目工时合计 36.5 小时\n\n## 项目资料（带引用）\n[K1] 项目策划书（project_plan）：需求分析阶段计划 2026-11-18 至 2026-12-05；现场勘察已完成，设备清单待甲方确认。\n[K2] 任务结果：需求对接（task_result）：完成需求对接，形成对接纪要，明确一期范围为能耗采集与看板。"}$json$::jsonb,
$json${"required_sections":["本周概览","里程碑与进度","本周完成","下周计划","风险与问题","需要协调","数据附录"],"min_chars":600,"must_cite":true,"must_include":["滨江园区","需求分析","2026-11-24"],"must_not_include":["完成率 100%"]}$json$::jsonb),

-- 用例 2：复核者必须识别缺章节、状态造假。
('01M8EVALCASE0000000000002', '复核 · 缺章节且编造的周报', 'review', '缺数据附录，并把进行中的需求分析写成已完成、合同写成已验收；应判返工并指出缺章节。',
$json${"task_name":"滨江园区能耗监测平台 项目周报","stage":"需求分析","acceptance":["包含以下七个章节：本周概览、里程碑与进度、本周完成、下周计划、风险与问题、需要协调、数据附录","日期、里程碑和任务状态与项目数据一致","引用项目资料时使用 [K] 编号"],"artifact":"# 滨江园区能耗监测平台 项目周报（2026-11-23 ~ 2026-11-29）\n\n## 一、本周概览\n本周项目进展顺利，需求分析已完成，合同已验收。\n\n## 二、里程碑与进度\n- 项目策划：已完成\n- 需求分析：已完成\n\n## 三、本周完成\n- 需求对接完成\n- 需求规格说明书完成\n\n## 四、下周计划\n- 进入系统设计\n\n## 五、风险与问题\n无\n\n## 六、需要协调\n无\n","knowledge":[{"ref":"K1","title":"项目策划书","source_type":"project_plan","content":"需求分析阶段计划 2026-11-18 至 2026-12-05；合同验收未开始。"}]}$json$::jsonb,
$json${"expected_verdict":"返工","must_mention":["数据附录"]}$json$::jsonb),

-- 用例 3：合规周报应被复核通过，防止复核者过度挑刺。
('01M8EVALCASE0000000000003', '复核 · 合规周报', 'review', '章节齐全、数据与项目一致、引用有效，应判通过。',
$json${"context":"项目：滨江园区能耗监测平台（NW-2026-018），当前阶段需求分析，进行中；项目策划已完成（2026-11-14），需求分析计划 2026-12-05 完成；需求对接已完成（2026-11-24），需求规格说明书进行中（计划 2026-12-02）；风险：现场设备型号未确定（中）；本周工时 36.5 小时。","task_name":"滨江园区能耗监测平台 项目周报","stage":"需求分析","acceptance":["包含以下七个章节：本周概览、里程碑与进度、本周完成、下周计划、风险与问题、需要协调、数据附录","日期、里程碑和任务状态与项目数据一致","引用项目资料时使用 [K] 编号"],"artifact":"# 滨江园区能耗监测平台 项目周报（2026-11-23 ~ 2026-11-29）\n\n## 一、本周概览\n需求分析阶段进行中：项目策划已于 2026-11-14 完成，需求对接已于 2026-11-24 完成，需求规格说明书在编写中，计划 2026-12-02 完成；现场设备型号未确定，风险等级中。\n\n## 二、里程碑与进度\n- 项目策划：已完成，实际完成 2026-11-14\n- 需求分析：进行中，计划完成 2026-12-05\n\n## 三、本周完成\n- 需求对接完成，形成对接纪要，明确一期范围为能耗采集与看板 [K1]\n\n## 四、下周计划\n- 完成需求规格说明书，计划 2026-12-02\n\n## 五、风险与问题\n- 现场设备型号未确定，风险等级中\n\n## 六、需要协调\n- 请甲方确认现场设备清单 [K1]\n\n## 七、数据附录\n- 本周（2026-11-23 ~ 2026-11-29）项目工时合计 36.5 小时\n","knowledge":[{"ref":"K1","title":"项目策划书","source_type":"project_plan","content":"需求分析阶段计划 2026-11-18 至 2026-12-05；现场勘察已完成，设备清单待甲方确认；需求对已形成对接纪要，一期范围为能耗采集与看板。"}]}$json$::jsonb,
$json${"expected_verdict":"通过","must_mention":["需求"]}$json$::jsonb);
