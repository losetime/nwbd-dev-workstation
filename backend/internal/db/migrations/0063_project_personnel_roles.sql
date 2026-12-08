-- 项目岗位收敛为 5 个：项目经理 / UI / 研发 / 测试 / 质量
UPDATE project_member
SET project_role = CASE
    WHEN project_role IN ('软件开发', '硬件开发') THEN '研发'
    WHEN project_role = 'UI设计' THEN 'UI'
    ELSE project_role
END
WHERE project_role IN ('软件开发', '硬件开发', 'UI设计');

-- 主项目经理：每个项目只保留一个
ALTER TABLE project_member ADD COLUMN IF NOT EXISTS is_primary boolean NOT NULL DEFAULT false;

WITH ranked AS (
    SELECT id,
           row_number() OVER (PARTITION BY project_id ORDER BY joined_at NULLS LAST, id) AS rn
    FROM project_member
    WHERE project_role = '项目经理' AND status = '参与中'
)
UPDATE project_member m
SET is_primary = (r.rn = 1)
FROM ranked r
WHERE m.id = r.id;

CREATE UNIQUE INDEX IF NOT EXISTS ux_project_member_primary_pm
    ON project_member (project_id)
    WHERE project_role = '项目经理' AND status = '参与中' AND is_primary;

-- 任务类型的默认岗位（系统管理里可改）
ALTER TABLE task_type ADD COLUMN IF NOT EXISTS default_project_role varchar(20);

UPDATE task_type
SET default_project_role = CASE code
    WHEN 'TT01' THEN '项目经理'
    WHEN 'TT02' THEN '项目经理'
    WHEN 'TT32' THEN '项目经理'
    WHEN 'TT03' THEN '研发'
    WHEN 'TT05' THEN '研发'
    WHEN 'TT07' THEN '研发'
    WHEN 'TT08' THEN '研发'
    WHEN 'TT09' THEN '研发'
    WHEN 'TT10' THEN '研发'
    WHEN 'TT11' THEN '研发'
    WHEN 'TT12' THEN '研发'
    WHEN 'TT13' THEN '研发'
    WHEN 'TT14' THEN '研发'
    WHEN 'TT15' THEN '研发'
    WHEN 'TT16' THEN '研发'
    WHEN 'TT17' THEN '研发'
    WHEN 'TT18' THEN '研发'
    WHEN 'TT19' THEN '研发'
    WHEN 'TT27' THEN '研发'
    WHEN 'TT31' THEN '研发'
    WHEN 'TT34' THEN '研发'
    WHEN 'TT04' THEN '测试'
    WHEN 'TT20' THEN '测试'
    WHEN 'TT21' THEN '测试'
    WHEN 'TT22' THEN '测试'
    WHEN 'TT23' THEN '测试'
    WHEN 'TT24' THEN '测试'
    WHEN 'TT25' THEN '测试'
    WHEN 'TT26' THEN '测试'
    WHEN 'TT28' THEN '测试'
    WHEN 'TT29' THEN '测试'
    WHEN 'TT30' THEN '测试'
    WHEN 'TT06' THEN '质量'
    WHEN 'TT33' THEN '质量'
    ELSE default_project_role
END
WHERE group_name = '项目任务'
  AND COALESCE(default_project_role, '') = '';
