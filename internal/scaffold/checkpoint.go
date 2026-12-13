package scaffold

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/gamearena/arena-toolkit/internal/apierr"
)

// CommitCheckpoint 在存在变更时提交一个检查点（规格确认/资源确认/check 通过/构建成功时由工具层调用）。
// 无 git 或无变更时静默成功，不阻断主流程。
func CommitCheckpoint(root, message string) error {
	if _, err := exec.LookPath("git"); err != nil {
		return nil
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		return nil
	}
	if err := runGit(root, "add", "-A"); err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "git add failed")
	}
	status, _ := exec.Command("git", "-C", root, "status", "--porcelain").Output()
	if strings.TrimSpace(string(status)) == "" {
		return nil
	}
	if err := runGit(root, "commit", "-q", "-m", message); err != nil {
		return apierr.Wrap(err, apierr.CodeUnavailable, "git commit failed")
	}
	return nil
}
