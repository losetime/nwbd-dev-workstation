// 生成表格行蓝图 tables.json（S8）
// 用法：node build-tables.mjs <输出目录>
import fs from 'node:fs';
import path from 'node:path';

const OUT = process.argv[2];
if (!OUT) {
  console.error('用法: node build-tables.mjs <输出目录>');
  process.exit(1);
}
fs.mkdirSync(OUT, { recursive: true });

const A = 'affff3';
const SNAKE = /^[a-z][a-z0-9_]*$/;

// 规则表列定义简写
const col = (n, key, bind, extra = {}) => ({ col: n, key, type: bind ? 'bind' : 'seq', bind, ...extra });

const entries = [
  {
    id: 'table.cover',
    title: '',
    section: '封面',
    kind: 'LAYOUT',
    locator: { caption: '', occurrence: 1 },
    style: A,
    grid: { columns: 12, widths: [1336, 617, 1055, 126, 258, 949, 455, 1423, 8, 1402, 1168, 126] },
    header: { rows: 0, cells: [] },
    segments: [
      { type: 'fixed', rows: [1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14], note: '封面版式区' },
      {
        type: 'repeat', source: 'revisions[]', min: 1, max: 8, key: 'revision.version',
        columns: [
          col(1, 'version', 'revision.version', { span: 1 }),
          col(2, 'date', 'revision.date', { span: 3 }),
          col(3, 'section', 'revision.section', { span: 2 }),
          col(4, 'editor', 'revision.editor', { span: 2 }),
          col(5, 'basis', 'revision.basis', { span: 3 })
        ]
      }
    ],
    columns: null,
    bindings: [
      { cell: 'R1C2', tokens: ['meta.doc.version'] },
      { cell: 'R1C4', tokens: ['meta.doc.status'] },
      { cell: 'R1C6', tokens: ['meta.doc.classification'] },
      { cell: 'R4C1', tokens: ['meta.project.name'] },
      { cell: 'R5C2', tokens: ['meta.doc.title'], text: '研制总结报告' },
      { cell: 'R6C2', tokens: ['meta.project.code', 'meta.system.short'], text: 'NW-{meta.project.code}-{meta.system.short}-SDSR' },
      { cell: 'R7C2', tokens: ['person.author'] },
      { cell: 'R8C2', tokens: ['person.reviewer'] },
      { cell: 'R9C2', tokens: ['person.approver'] }
    ],
    merges: [],
    caption: { pattern: '', numbered: false, position: 'none' },
    empty: 'keep_header_pending',
    validate: { minDataRows: 1, maxDataRows: 8 }
  },
  {
    id: 'table.software_inventory',
    title: '软件规模一览表',
    section: '1.2',
    kind: 'DYNAMIC',
    locator: { caption: '软件规模一览表', occurrence: 1 },
    style: A,
    grid: { columns: 11, widths: [457, 1090, 1042, 634, 771, 999, 1056, 643, 690, 962, 924] },
    header: { rows: 1, cells: ['序号', '系统名称', '软件名称', '软件类型', '重要/安全等级', '运行环境', '开发环境', '编程语言', '版本', '代码规模', '研制单位'] },
    segments: [{ type: 'repeat', source: 'software[]', min: 1, max: 10, key: 'software.id' }],
    columns: [
      col(1, 'seq', null),
      col(2, 'system', 'software.system_name'),
      col(3, 'software', 'software.name'),
      col(4, 'type', 'software.type'),
      col(5, 'level', 'software.level'),
      col(6, 'runtime', 'software.runtime_env'),
      col(7, 'dev_env', 'software.dev_env'),
      col(8, 'language', 'software.language'),
      col(9, 'version', 'software.version'),
      col(10, 'code_size', 'software.code_lines'),
      col(11, 'developer', 'software.developer')
    ],
    bindings: null,
    merges: [],
    caption: { pattern: '软件规模一览表', numbered: true, position: 'above' },
    empty: 'keep_header_pending',
    validate: { minDataRows: 1, maxDataRows: 10 }
  },
  {
    id: 'table.reference_docs',
    title: '软件研制依据文档表',
    section: '2',
    kind: 'DYNAMIC',
    locator: { caption: '软件研制依据文档表', occurrence: 1 },
    style: A,
    grid: { columns: 5, widths: [802, 1913, 2797, 1702, 2927] },
    header: { rows: 1, cells: ['序号', '文档标识', '文档名称', '发布日期', '作者/来源机构'] },
    segments: [
      { type: 'fixed', rows: [2, 3, 4, 5, 6, 7, 8, 9, 10], note: '9 条军用标准与法规' },
      { type: 'repeat', source: 'references[]', min: 0, max: 20, key: 'ref.code' }
    ],
    columns: [
      col(1, 'seq', null),
      col(2, 'code', 'ref.code'),
      col(3, 'name', 'ref.name'),
      col(4, 'date', 'ref.date'),
      col(5, 'issuer', 'ref.issuer')
    ],
    bindings: null,
    merges: [],
    caption: { pattern: '软件研制依据文档表', numbered: true, position: 'above' },
    empty: 'keep_header_pending',
    validate: { minDataRows: 0, maxDataRows: 20 }
  },
  {
    id: 'table.dev_process',
    title: '软件研发过程表',
    section: '5.1',
    kind: 'DYNAMIC',
    locator: { caption: '软件研发过程表', occurrence: 1 },
    style: A,
    grid: { columns: 6, widths: [495, 1900, 2471, 1718, 1338, 1346] },
    header: { rows: 1, cells: ['序号', '阶段', '主要任务', '合同要求时间', '实际完成时间', '完成情况'] },
    segments: [{ type: 'repeat', source: 'phases[]', min: 1, max: 20, key: 'phase.id' }],
    columns: [
      col(1, 'seq', null),
      col(2, 'phase', 'phase.name'),
      col(3, 'tasks', 'phase.tasks'),
      col(4, 'plan_date', 'phase.plan_date'),
      col(5, 'actual_date', 'phase.actual_date'),
      col(6, 'result', 'phase.result')
    ],
    bindings: null,
    merges: [],
    caption: { pattern: '软件研发过程表', numbered: true, position: 'above' },
    empty: 'keep_header_pending',
    validate: { minDataRows: 1, maxDataRows: 20 }
  },
  {
    id: 'table.review_requirement',
    title: '需求规格说明评审意见闭环表',
    section: '5.1.1',
    kind: 'DYNAMIC',
    locator: { caption: '需求规格说明评审意见闭环表', occurrence: 1 },
    style: A,
    grid: { columns: 4, widths: [834, 2932, 1320, 4182] },
    header: { rows: 1, cells: ['序号', '专家意见', '专家姓名', '处理结果'] },
    segments: [{ type: 'repeat', source: 'reviews[].opinions[]', min: 1, max: 30, key: 'review.id' }],
    columns: [
      col(1, 'seq', null),
      col(2, 'opinion', 'opinion.text'),
      col(3, 'expert', 'review.expert'),
      col(4, 'result', 'opinion.result')
    ],
    bindings: null,
    merges: [{ columns: [1, 2, 3], key: 'review.id' }],
    caption: { pattern: '需求规格说明评审意见闭环表', numbered: true, position: 'above' },
    empty: 'keep_header_pending',
    validate: { minDataRows: 1, maxDataRows: 30 }
  },
  {
    id: 'table.review_design',
    title: '系统设计评审意见闭环表',
    section: '5.1.2',
    kind: 'DYNAMIC',
    locator: { caption: '系统设计评审意见闭环表', occurrence: 1 },
    style: A,
    grid: { columns: 4, widths: [806, 3025, 1407, 4030] },
    header: { rows: 1, cells: ['序号', '专家意见', '专家姓名', '处理结果'] },
    segments: [{ type: 'repeat', source: 'reviews[].opinions[]', min: 1, max: 30, key: 'review.id' }],
    columns: [
      col(1, 'seq', null),
      col(2, 'opinion', 'opinion.text'),
      col(3, 'expert', 'review.expert'),
      col(4, 'result', 'opinion.result')
    ],
    bindings: null,
    merges: [{ columns: [1, 2, 3], key: 'review.id' }],
    caption: { pattern: '系统设计评审意见闭环表', numbered: true, position: 'above' },
    empty: 'keep_header_pending',
    validate: { minDataRows: 1, maxDataRows: 30 }
  },
  {
    id: 'table.selftest_stats',
    title: '系统自测试情况说明表',
    section: '5.1.3',
    kind: 'DYNAMIC',
    locator: { caption: '系统自测试情况说明表', occurrence: 1 },
    style: A,
    grid: { columns: 5, widths: [992, 2593, 2095, 1794, 1794] },
    header: { rows: 1, cells: ['序号', '功能模块', '功能点', '测试数量', '通过数量'] },
    segments: [{ type: 'repeat', source: 'selftest[]', min: 1, max: 30, key: 'item.id' }],
    columns: [
      col(1, 'seq', null),
      col(2, 'module', 'module.name'),
      col(3, 'function', 'item.function'),
      col(4, 'case_count', 'item.case_count'),
      col(5, 'pass_count', 'item.pass_count')
    ],
    bindings: null,
    merges: [],
    caption: { pattern: '系统自测试情况说明表', numbered: true, position: 'above' },
    empty: 'keep_header_pending',
    validate: { minDataRows: 1, maxDataRows: 30 }
  },
  {
    id: 'table.system_test_stats',
    title: '首轮测试用例执行情况统计表',
    section: '5.1.4',
    kind: 'FIXED',
    locator: { caption: '首轮测试用例执行情况统计表', occurrence: 1 },
    style: A,
    grid: { columns: 4, widths: [3105, 1559, 2835, 1542] },
    header: { rows: 0, cells: [] },
    segments: [{ type: 'fixed', rows: [1, 2, 3, 4, 5, 6, 7, 8, 9, 10], note: '10 项统计口径固定' }],
    columns: null,
    bindings: [
      { cell: 'R1C2', tokens: ['system_test.item_count'] },
      { cell: 'R2C2', tokens: ['system_test.func_cases'] },
      { cell: 'R3C2', tokens: ['system_test.perf_cases'] },
      { cell: 'R4C2', tokens: ['system_test.interface_cases'] },
      { cell: 'R5C2', tokens: ['system_test.other_cases'] },
      { cell: 'R6C2', tokens: ['system_test.completeness_cases'] },
      { cell: 'R7C2', tokens: ['system_test.total_cases'] },
      { cell: 'R8C2', tokens: ['system_test.executed_cases'] },
      { cell: 'R8C4', tokens: ['system_test.passed_cases'] },
      { cell: 'R9C2', tokens: ['system_test.partial_cases'] },
      { cell: 'R9C4', tokens: ['system_test.failed_cases'] },
      { cell: 'R10C2', tokens: ['system_test.not_executed_cases'] }
    ],
    merges: [],
    caption: { pattern: '首轮测试用例执行情况统计表', numbered: true, position: 'above' },
    empty: 'keep_header_pending',
    validate: { minDataRows: 0, maxDataRows: 0 }
  },
  {
    id: 'table.review_release',
    title: '系统出厂审核评审意见闭环表',
    section: '5.1.5',
    kind: 'DYNAMIC',
    locator: { caption: '系统出厂审核评审意见闭环表', occurrence: 1 },
    style: A,
    grid: { columns: 4, widths: [834, 2932, 1320, 4182] },
    header: { rows: 1, cells: ['序号', '专家意见', '专家姓名', '处理结果'] },
    segments: [{ type: 'repeat', source: 'reviews[].opinions[]', min: 1, max: 30, key: 'review.id' }],
    columns: [
      col(1, 'seq', null),
      col(2, 'opinion', 'opinion.text'),
      col(3, 'expert', 'review.expert'),
      col(4, 'result', 'opinion.result')
    ],
    bindings: null,
    merges: [{ columns: [1, 2, 3], key: 'review.id' }],
    caption: { pattern: '系统出厂审核评审意见闭环表', numbered: true, position: 'above' },
    empty: 'keep_header_pending',
    validate: { minDataRows: 1, maxDataRows: 30 }
  },
  {
    id: 'table.thirdparty_survey',
    title: '第三方测评机构调研情况说明表',
    section: '5.1.7',
    kind: 'DYNAMIC',
    locator: { caption: '第三方测评机构调研情况说明表', occurrence: 1 },
    style: A,
    grid: { columns: 4, widths: [786, 2059, 4788, 1635] },
    header: { rows: 1, cells: ['序号', '机构名称', '具备资质', '意见与建议'] },
    segments: [{ type: 'repeat', source: 'thirdparties[]', min: 1, max: 5, key: 'thirdparty.id' }],
    columns: [
      col(1, 'seq', null),
      col(2, 'name', 'thirdparty.name'),
      col(3, 'qualification', 'thirdparty.qualifications'),
      col(4, 'advice', 'thirdparty.capability')
    ],
    bindings: null,
    merges: [],
    caption: { pattern: '第三方测评机构调研情况说明表', numbered: true, position: 'above' },
    empty: 'keep_header_pending',
    validate: { minDataRows: 1, maxDataRows: 5 }
  },
  {
    id: 'table.module_functions',
    title: '{{module.name}}功能需求一览表',
    section: '5.2',
    kind: 'INSTANCE',
    locator: { caption: '功能需求一览表', occurrence: 1 },
    instances: { source: 'modules[]', sectionPattern: '5.2.*', count: 4, titleField: 'name' },
    style: A,
    grid: { columns: 4, widths: [758, 2856, 4530, 1143] },
    header: { rows: 1, cells: ['序号', '功能需求', '功能描述', '备注'] },
    segments: [{ type: 'repeat', source: 'module.functions[]', min: 1, max: 40, key: 'function.id' }],
    columns: [
      col(1, 'seq', null),
      col(2, 'requirement', 'function.name'),
      col(3, 'description', 'function.description'),
      col(4, 'remark', 'function.remark')
    ],
    bindings: null,
    merges: [],
    caption: { pattern: '{{module.name}}功能需求一览表', numbered: true, position: 'above' },
    empty: 'keep_header_pending',
    validate: { minDataRows: 1, maxDataRows: 40 }
  },
  {
    id: 'table.phase_plan',
    title: '第{{phase.ordinal_cn}}阶段研制计划情况表',
    section: '5.4.1',
    kind: 'INSTANCE',
    locator: { caption: '阶段研制计划情况表', occurrence: 1 },
    instances: { source: 'phases[]', sectionPattern: '5.4.1.*', count: 2, titleField: 'ordinal_cn' },
    style: A,
    grid: { columns: 6, widths: [875, 1985, 1474, 1062, 2888, 984] },
    header: { rows: 1, cells: ['序号', '完成内容', '完成进度', '成果', '检验方式', '检查结果'] },
    segments: [{ type: 'repeat', source: 'phase.tasks[]', min: 1, max: 30, key: 'task.id' }],
    columns: [
      col(1, 'seq', null),
      col(2, 'content', 'task.content'),
      col(3, 'progress', 'task.progress'),
      col(4, 'artifact', 'task.artifact'),
      col(5, 'check_method', 'task.check_method'),
      col(6, 'check_result', 'task.check_result')
    ],
    bindings: null,
    merges: [],
    caption: { pattern: '第{{phase.ordinal_cn}}阶段研制计划情况表', numbered: true, position: 'above' },
    empty: 'keep_header_pending',
    validate: { minDataRows: 1, maxDataRows: 30 }
  },
  {
    id: 'table.unit_test_plan',
    title: '系统单元测试计划表',
    section: '5.4.2.3',
    kind: 'FIXED',
    locator: { caption: '系统单元测试计划表', occurrence: 1 },
    style: A,
    grid: { columns: 4, widths: [1006, 1368, 4317, 2577] },
    header: { rows: 1, cells: ['序号', '测试内容', '测试方式', '计划测试截止时间'] },
    segments: [{ type: 'fixed', rows: [2], note: '单行计划' }],
    columns: null,
    bindings: [{ cell: 'R2C4', tokens: ['test_plans.unit.deadline'] }],
    merges: [],
    caption: { pattern: '系统单元测试计划表', numbered: true, position: 'above' },
    empty: 'keep_header_pending',
    validate: { minDataRows: 1, maxDataRows: 1 }
  },
  {
    id: 'table.integration_test_plan',
    title: '系统单元与集成测试计划表',
    section: '5.5.3',
    kind: 'FIXED',
    locator: { caption: '系统单元与集成测试计划表', occurrence: 1 },
    style: A,
    grid: { columns: 4, widths: [1006, 2128, 3557, 2577] },
    header: { rows: 1, cells: ['序号', '测试内容', '测试方式', '计划测试截止时间'] },
    segments: [{ type: 'fixed', rows: [2], note: '单行计划' }],
    columns: null,
    bindings: [{ cell: 'R2C4', tokens: ['test_plans.integration.deadline'] }],
    merges: [],
    caption: { pattern: '系统单元与集成测试计划表', numbered: true, position: 'above' },
    empty: 'keep_header_pending',
    validate: { minDataRows: 1, maxDataRows: 1 }
  },
  {
    id: 'table.csci_test_plan',
    title: '系统CSCI合格性测试计划表',
    section: '5.6.3',
    kind: 'FIXED',
    locator: { caption: '系统CSCI合格性测试计划表', occurrence: 1 },
    style: A,
    grid: { columns: 4, widths: [1006, 2128, 3557, 2577] },
    header: { rows: 1, cells: ['序号', '测试内容', '测试方式', '计划测试截止时间'] },
    segments: [{ type: 'fixed', rows: [2], note: '单行计划' }],
    columns: null,
    bindings: [{ cell: 'R2C4', tokens: ['test_plans.csci.deadline'] }],
    merges: [],
    caption: { pattern: '系统CSCI合格性测试计划表', numbered: true, position: 'above' },
    empty: 'keep_header_pending',
    validate: { minDataRows: 1, maxDataRows: 1 }
  },
  {
    id: 'table.hwci_test_plan',
    title: '系统CSCI/HWCI集成和测试计划表',
    section: '5.7.3',
    kind: 'FIXED',
    locator: { caption: '系统CSCI/HWCI集成和测试计划表', occurrence: 1 },
    style: A,
    grid: { columns: 4, widths: [1006, 2128, 3557, 2577] },
    header: { rows: 1, cells: ['序号', '测试内容', '测试方式', '计划测试截止时间'] },
    segments: [{ type: 'fixed', rows: [2], note: '单行计划，随 5.7 条件节删除' }],
    columns: null,
    bindings: [{ cell: 'R2C4', tokens: ['test_plans.hwci.deadline'] }],
    merges: [],
    caption: { pattern: '系统CSCI/HWCI集成和测试计划表', numbered: true, position: 'above' },
    empty: 'drop',
    validate: { minDataRows: 1, maxDataRows: 1 }
  },
  {
    id: 'table.quality_issues',
    title: '质量控制解决情况表',
    section: '6.1',
    kind: 'DYNAMIC',
    locator: { caption: '质量控制解决情况表', occurrence: 1 },
    style: A,
    grid: { columns: 4, widths: [939, 4290, 1980, 2059] },
    header: { rows: 1, cells: ['序号', '研制阶段', '质量问题', '解决问题'] },
    segments: [{ type: 'repeat', source: 'quality_issues[]', min: 1, max: 30, key: 'issue.id' }],
    columns: [
      col(1, 'seq', null),
      col(2, 'phase', 'issue.phase'),
      col(3, 'problem', 'issue.problem'),
      col(4, 'solution', 'issue.solution')
    ],
    bindings: null,
    merges: [],
    caption: { pattern: '质量控制解决情况表', numbered: true, position: 'above' },
    empty: 'keep_header_pending',
    validate: { minDataRows: 1, maxDataRows: 30 }
  },
  {
    id: 'table.team_roles',
    title: '项目组成员',
    section: '7.1',
    kind: 'FIXED',
    locator: { caption: '项目组成员', occurrence: 1 },
    style: A,
    grid: { columns: 4, widths: [1690, 5490, 1133, 955] },
    header: { rows: 1, cells: ['角色', '能力需求', '人员', '备注'] },
    segments: [{ type: 'fixed', rows: [2, 3, 4, 5, 6], note: '5 个固定角色' }],
    columns: null,
    bindings: [
      { cell: 'R2C3', tokens: ['team.roles.leader'] },
      { cell: 'R3C3', tokens: ['team.roles.tester'], note: '多人以、连接' },
      { cell: 'R4C3', tokens: ['team.roles.config_manager'] },
      { cell: 'R5C3', tokens: ['team.roles.quality_manager'] },
      { cell: 'R6C3', tokens: ['team.roles.developer'], note: 'S9 新增行' }
    ],
    merges: [],
    caption: { pattern: '项目组成员', numbered: true, position: 'above' },
    empty: 'keep_header_pending',
    validate: { minDataRows: 5, maxDataRows: 5 }
  },
  {
    id: 'table.review_records',
    title: '评审记录表',
    section: '7.3',
    kind: 'DYNAMIC',
    locator: { caption: '评审记录表', occurrence: 1 },
    style: A,
    grid: { columns: 6, widths: [944, 1461, 2402, 1985, 1277, 1199] },
    header: { rows: 1, cells: ['序号', '审查内容', '审查形式', '评审报告', '发现问题', '回归问题'] },
    segments: [{ type: 'repeat', source: 'reviews[]', min: 1, max: 30, key: 'review.report_id' }],
    columns: [
      col(1, 'seq', null),
      col(2, 'content', 'review.content'),
      col(3, 'form', 'review.form'),
      col(4, 'report', 'review.report'),
      col(5, 'found', 'review.found'),
      col(6, 'regression', 'review.regression')
    ],
    bindings: null,
    merges: [{ columns: [4, 5, 6], key: 'review.report_id' }],
    caption: { pattern: '评审记录表', numbered: true, position: 'above' },
    empty: 'keep_header_pending',
    validate: { minDataRows: 1, maxDataRows: 30 }
  },
  {
    id: 'table.tech_issues',
    title: '技术问题解决记录表',
    section: '8.1',
    kind: 'DYNAMIC',
    locator: { caption: '技术问题解决记录表', occurrence: 1 },
    style: A,
    grid: { columns: 5, widths: [703, 1555, 3253, 2406, 1351] },
    header: { rows: 1, cells: ['序号', '问题类型', '问题及原因分析', '解决方案', '是否解决'] },
    segments: [{ type: 'repeat', source: 'tech_issues[]', min: 1, max: 30, key: 'issue.type' }],
    columns: [
      col(1, 'seq', null),
      col(2, 'type', 'issue.type'),
      col(3, 'analysis', 'issue.analysis'),
      col(4, 'solution', 'issue.solution'),
      col(5, 'resolved', 'issue.resolved')
    ],
    bindings: null,
    merges: [{ columns: [2], key: 'issue.type' }],
    caption: { pattern: '技术问题解决记录表', numbered: true, position: 'above' },
    empty: 'keep_header_pending',
    validate: { minDataRows: 1, maxDataRows: 30 }
  },
  {
    id: 'table.contract_metrics',
    title: '合同指标满足情况说明表',
    section: '11.2',
    kind: 'DYNAMIC',
    locator: { caption: '合同指标满足情况说明表', occurrence: 1 },
    style: A,
    grid: { columns: 4, widths: [4238, 992, 709, 3329] },
    header: { rows: 2, cells: [['合同', '合同', '满足情况', '满足情况'], ['合同要求', '章节号', '是否满足', '满足情况']] },
    segments: [{ type: 'repeat', source: 'contract_metrics[]', min: 1, max: 30, key: 'metric.id' }],
    columns: [
      col(1, 'requirement', 'metric.requirement'),
      col(2, 'section', 'metric.section'),
      col(3, 'satisfied', 'metric.satisfied'),
      col(4, 'detail', 'metric.detail')
    ],
    bindings: null,
    merges: [],
    caption: { pattern: '合同指标满足情况说明表', numbered: true, position: 'above' },
    empty: 'keep_header_pending',
    validate: { minDataRows: 1, maxDataRows: 30 }
  },
  {
    id: 'table.software_deliverables',
    title: '软件交付成果表',
    section: '12.1',
    kind: 'DYNAMIC',
    locator: { caption: '软件交付成果表', occurrence: 1 },
    style: A,
    grid: { columns: 6, widths: [980, 4109, 1275, 1134, 851, 919] },
    header: { rows: 1, cells: ['序号', '产品名称', '规格型号', '单位', '数量', '备注'] },
    segments: [{ type: 'repeat', source: 'deliverables.software[]', min: 1, max: 10, key: 'deliverable.id' }],
    columns: [
      col(1, 'seq', null),
      col(2, 'name', 'deliverable.name', { suffix: '（含源代码、可执行文件等）' }),
      col(3, 'model', 'deliverable.model', { empty: '定制' }),
      col(4, 'unit', 'deliverable.unit', { empty: '套' }),
      col(5, 'quantity', 'deliverable.quantity', { empty: '1' }),
      col(6, 'remark', 'deliverable.remark')
    ],
    bindings: null,
    merges: [],
    caption: { pattern: '软件交付成果表', numbered: true, position: 'above' },
    empty: 'keep_header_pending',
    validate: { minDataRows: 1, maxDataRows: 10 }
  },
  {
    id: 'table.doc_deliverables',
    title: '文档交付成果表',
    section: '12.2',
    kind: 'DYNAMIC',
    locator: { caption: '文档交付成果表', occurrence: 1 },
    style: A,
    grid: { columns: 5, widths: [979, 5670, 708, 708, 1203] },
    header: { rows: 1, cells: ['序号', '名称', '单位', '数量', '备注'] },
    segments: [{ type: 'repeat', source: 'deliverables.docs[]', min: 1, max: 30, key: 'deliverable.id' }],
    columns: [
      col(1, 'seq', null),
      col(2, 'name', 'deliverable.name'),
      col(3, 'unit', 'deliverable.unit', { empty: '套' }),
      col(4, 'quantity', 'deliverable.quantity', { empty: '1' }),
      col(5, 'remark', 'deliverable.remark')
    ],
    bindings: null,
    merges: [],
    caption: { pattern: '文档交付成果表', numbered: true, position: 'above' },
    empty: 'keep_header_pending',
    validate: { minDataRows: 1, maxDataRows: 30 }
  },
  {
    id: 'table.model_deliverables',
    title: '模型交付成果表',
    section: '12.3',
    kind: 'DYNAMIC',
    locator: { caption: '模型交付成果表', occurrence: 1 },
    style: A,
    grid: { columns: 4, widths: [662, 1733, 6056, 817] },
    header: { rows: 1, cells: ['序号', '模型类型', '模型名称', '备注'] },
    segments: [{ type: 'repeat', source: 'deliverables.models[]', min: 0, max: 30, key: 'deliverable.type' }],
    columns: [
      col(1, 'seq', null),
      col(2, 'type', 'deliverable.type'),
      col(3, 'name', 'deliverable.name'),
      col(4, 'remark', 'deliverable.remark')
    ],
    bindings: null,
    merges: [{ columns: [2], key: 'deliverable.type' }],
    caption: { pattern: '模型交付成果表', numbered: true, position: 'above' },
    empty: 'drop',
    validate: { minDataRows: 0, maxDataRows: 30 }
  },
  {
    id: 'table.functional_performance',
    title: '功性能满足情况说明表',
    section: '13.2',
    kind: 'DYNAMIC',
    locator: { caption: '功性能满足情况说明表', occurrence: 1 },
    style: A,
    grid: { columns: 3, widths: [1101, 4554, 3613] },
    header: { rows: 1, cells: ['序号', '功性能指标', '满足情况'] },
    segments: [{ type: 'repeat', source: 'metrics[]', min: 1, max: 30, key: 'metric.id' }],
    columns: [
      col(1, 'seq', null),
      col(2, 'metric', 'metric.name'),
      col(3, 'status', 'metric.status')
    ],
    bindings: null,
    merges: [],
    caption: { pattern: '功性能满足情况说明表', numbered: true, position: 'above' },
    empty: 'keep_header_pending',
    validate: { minDataRows: 1, maxDataRows: 30 }
  }
];

// 统计物理表数：INSTANCE 按其实例数计
const physicalCount = entries.reduce((n, e) => n + (e.kind === 'INSTANCE' ? e.instances.count : 1), 0);

// 派生单元格 token
for (const e of entries) {
  const tokens = [];
  if (e.columns) {
    for (const c of e.columns) if (c.type === 'bind') tokens.push(`table.${e.id.slice(6)}.${c.key}`);
  }
  if (e.segments) {
    for (const s of e.segments) {
      if (s.columns) for (const c of s.columns) if (c.type === 'bind') tokens.push(`table.${e.id.slice(6)}.${c.key}`);
    }
  }
  e.cellTokens = tokens;
}

const out = {
  version: '1.0',
  generatedAt: new Date().toISOString(),
  source: 'template.docx 实测 + 表格行蓝图详细设计.md v1.0',
  physicalTableCount: physicalCount,
  entryCount: entries.length,
  entries
};

const file = path.join(OUT, 'tables.json');
fs.writeFileSync(file, JSON.stringify(out, null, 2), 'utf8');

// 控制台摘要
const kinds = {};
for (const e of entries) kinds[e.kind] = (kinds[e.kind] || 0) + 1;
const tokenCount = entries.reduce((n, e) => n + e.cellTokens.length, 0);
console.log(`条目 ${entries.length}，物理表 ${physicalCount}`);
console.log(`类型 ${JSON.stringify(kinds)}`);
console.log(`语义单元格 token ${tokenCount} 条`);
console.log(`已写入 ${file}`);
