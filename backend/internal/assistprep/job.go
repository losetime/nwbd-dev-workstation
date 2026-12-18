package assistprep

import (
	"context"
	"fmt"
	"time"

	"nwbd-dev-workstation/internal/store"
)

const (
	prepareJobMaxAttempts = 5
	prepareJobStaleAfter  = 10 * time.Minute
	prepareJobRetryBase   = 5 * time.Second
	prepareJobRetryMax    = 5 * time.Minute
	prepareJobTimeout     = 3 * time.Minute
)

// RunJobs 定时认领并执行持久化的采购智能核对准备作业，直到上下文取消。
func (p *Preparer) RunJobs(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 2 * time.Second
	}
	p.log.Info("采购智能核对准备作业循环已启动", "interval", interval)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		p.ProcessJobsOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// ProcessJobsOnce 认领并处理当前所有到期作业，返回处理条数（单测可调用）。
func (p *Preparer) ProcessJobsOnce(ctx context.Context) int {
	processed := 0
	for {
		if ctx.Err() != nil {
			return processed
		}
		job, err := p.store.ClaimTaskAssistPrepareJob(ctx, prepareJobStaleAfter, prepareJobMaxAttempts)
		if err != nil {
			p.log.Warn("认领采购智能核对准备作业失败", "error", err)
			return processed
		}
		if job == nil {
			return processed
		}
		processed++
		p.runPrepareJob(ctx, job)
	}
}

func (p *Preparer) failJob(ctx context.Context, job *store.TaskAssistPrepareJob, cause error, retry bool) {
	status := "failed"
	var nextRetry *time.Time
	if retry && job.Attempts < prepareJobMaxAttempts {
		delay := prepareJobRetryBase
		for i := 1; i < job.Attempts; i++ {
			delay *= 2
			if delay >= prepareJobRetryMax {
				delay = prepareJobRetryMax
				break
			}
		}
		at := time.Now().Add(delay)
		nextRetry = &at
		status = "pending"
	}
	if err := p.store.FailTaskAssistPrepareJob(ctx, job.ID, cause.Error(), status, nextRetry); err != nil {
		p.log.Warn("记录采购智能核对准备作业失败状态失败", "job", job.ID, "error", err)
	}
	p.log.Warn("采购智能核对准备作业失败",
		"job", job.ID, "task", job.TaskID, "event", job.EventID,
		"attempt", job.Attempts, "retry", status == "pending", "error", cause)
}

func (p *Preparer) runPrepareJob(ctx context.Context, job *store.TaskAssistPrepareJob) {
	project, err := p.store.GetProject(ctx, job.ProjectID)
	if err != nil {
		p.failJob(ctx, job, fmt.Errorf("读取项目失败：%w", err), true)
		return
	}
	if project == nil {
		p.failJob(ctx, job, fmt.Errorf("项目不存在：%s", job.ProjectID), false)
		return
	}
	task, err := p.store.GetBoardTask(ctx, job.TaskID)
	if err != nil {
		p.failJob(ctx, job, fmt.Errorf("读取任务失败：%w", err), true)
		return
	}
	if task == nil {
		p.failJob(ctx, job, fmt.Errorf("任务不存在：%s", job.TaskID), false)
		return
	}
	jobCtx, cancel := context.WithTimeout(ctx, prepareJobTimeout)
	defer cancel()
	if err := p.Prepare(jobCtx, project, task, job.EventID, job.FileURL); err != nil {
		p.failJob(ctx, job, err, true)
		return
	}
	if err := p.store.CompleteTaskAssistPrepareJob(ctx, job.ID); err != nil {
		p.log.Warn("标记采购智能核对准备作业完成失败", "job", job.ID, "error", err)
	}
}
