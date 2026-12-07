package list

import (
	"fmt"

	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

// addPageFlags 给 list 命令注册共享分页 flags（服务端 graph/nodes 默认 pageSize=500）。
func addPageFlags(cmd *cobra.Command, page, pageSize *int) {
	cmd.Flags().IntVar(page, "page", 0, "Page number (1-based; default server page 1)")
	cmd.Flags().IntVar(pageSize, "page-size", 0, "Page size (default server 500)")
}

// noteTruncation 在结果被分页截断时向 stderr 打印提示。
func noteTruncation(io *iostreams.IOStreams, shown, total int) {
	if total > shown {
		_, _ = fmt.Fprintf(io.ErrOut, "[NOTE] showing %d of %d resources (result truncated; use --page/--page-size)\n", shown, total)
	}
}

// pageOf 构造 API 分页参数。
func pageOf(page, pageSize int) api.Page {
	return api.Page{Page: page, PageSize: pageSize}
}
