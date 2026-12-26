// Package requirement models versioned requirements independently of designs.
package requirement

import (
	"context"
	"errors"
	"strings"
)

type Status string

const (
	Pending   Status = "pending"
	Confirmed Status = "confirmed"
	Rejected  Status = "rejected"
)

type Requirement struct {
	ID          string   `json:"id" yaml:"id"`
	Version     int      `json:"version" yaml:"version"`
	Source      string   `json:"source" yaml:"source"`
	Status      Status   `json:"status" yaml:"status"`
	Description string   `json:"description" yaml:"description"`
	Acceptance  []string `json:"acceptance" yaml:"acceptance"`
	Related     []string `json:"related,omitempty" yaml:"related,omitempty"`
}

func (r Requirement) Validate() error {
	if strings.TrimSpace(r.ID) == "" || strings.TrimSpace(r.Source) == "" || strings.TrimSpace(r.Description) == "" {
		return errors.New("需求 ID、来源和描述不能为空")
	}
	if r.Version < 1 {
		return errors.New("需求版本必须为正整数")
	}
	switch r.Status {
	case Pending, Confirmed, Rejected:
	default:
		return errors.New("未知确认状态")
	}
	if len(r.Acceptance) == 0 {
		return errors.New("缺少验收条件")
	}
	for _, a := range r.Acceptance {
		if strings.TrimSpace(a) == "" {
			return errors.New("验收条件不能为空")
		}
	}
	seen := make(map[string]bool)
	for _, id := range r.Related {
		switch {
		case strings.TrimSpace(id) == "":
			return errors.New("关联需求 ID 不能为空")
		case id == r.ID:
			return errors.New("需求不能关联自身：" + id)
		case seen[id]:
			return errors.New("请删除重复的关联需求：" + id)
		}
		seen[id] = true
	}
	return nil
}

// Repository addresses immutable revisions by stable ID and version.
type Repository interface {
	Get(ctx context.Context, id string, version int) (Requirement, error)
	Add(ctx context.Context, revision Requirement) error
}
