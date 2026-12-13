package api

import (
	"net/http"
)

// rejectIfVoided 已废弃任务拒绝一切写操作（开始、完成、改状态、上传、子任务、任务包……）。
// 返回 true 表示已写出错误响应，调用方应直接 return。
// 状态本身在 store 层还有 SQL 兜底，这里是为了给出明确提示、并避免产生
// 「任务已完成 / 已废弃」这类会误导人的事件与工时记录。
func rejectIfVoided(w http.ResponseWriter, status string) bool {
	if status != "已废弃" {
		return false
	}
	writeError(w, http.StatusConflict, "TASK_VOIDED", "任务已废弃，不能进行该操作", nil)
	return true
}
