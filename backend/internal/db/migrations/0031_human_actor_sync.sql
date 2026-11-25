-- 0031 人员变动同步到 actor
--
-- 通讯录同步会新增/更新 app_user；actor 必须跟着更新，否则新同事没有 actor，
-- 后续任务/事件引用 actor 时会缺人。这里用触发器保证一致，应用层不用记两套。

CREATE OR REPLACE FUNCTION sync_human_actor() RETURNS trigger AS $$
BEGIN
    INSERT INTO actor (id, kind, name, status)
    VALUES (
        NEW.id, 'human', NEW.name,
        CASE WHEN NEW.status = '在职' THEN '启用' ELSE '停用' END
    )
    ON CONFLICT (id) DO UPDATE SET
        name = EXCLUDED.name,
        status = EXCLUDED.status,
        updated_at = now();

    INSERT INTO human_profile (actor_id, user_id)
    VALUES (NEW.id, NEW.id)
    ON CONFLICT (actor_id) DO NOTHING;

    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_app_user_actor ON app_user;
CREATE TRIGGER trg_app_user_actor
AFTER INSERT OR UPDATE OF name, status ON app_user
FOR EACH ROW EXECUTE FUNCTION sync_human_actor();
