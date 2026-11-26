-- 0037 M4 项目知识库
--
-- 把项目文档、产出、任务结果、决策索引成可检索的知识块；
-- 执行者和复核者拿到的上下文包带引用，评测使用现有 run/review/gate 数据。

CREATE TABLE knowledge_doc (
    id          VARCHAR(26) PRIMARY KEY,
    project_id  VARCHAR(26) NOT NULL REFERENCES project (id) ON DELETE CASCADE,
    source_type VARCHAR(32) NOT NULL,
    source_id   VARCHAR(64) NOT NULL,
    title       VARCHAR(255) NOT NULL,
    content     TEXT NOT NULL DEFAULT '',
    metadata    JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (project_id, source_type, source_id)
);

CREATE INDEX ix_knowledge_doc_project ON knowledge_doc (project_id, updated_at DESC);

CREATE TABLE knowledge_chunk (
    id          VARCHAR(26) PRIMARY KEY,
    doc_id      VARCHAR(26) NOT NULL REFERENCES knowledge_doc (id) ON DELETE CASCADE,
    project_id  VARCHAR(26) NOT NULL,
    chunk_index INTEGER NOT NULL,
    content     TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX ix_knowledge_chunk_project ON knowledge_chunk (project_id);
