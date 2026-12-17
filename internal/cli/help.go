package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"
)

func printRootHelp(output io.Writer) {
	fmt.Fprintln(output, "HHC CLI — 家教會軟體命令列工具\n\n指令")
	for _, group := range commandGroups {
		fmt.Fprintf(output, "  %-12s %s\n", group.name, group.summary)
	}
	fmt.Fprintln(output, "\n查看操作方式：hhc <指令> -h\n錄影範例：hhc recordings upload -h")
}

// Help is handled before authentication, bundle verification or operation
// creation. Only known command paths are accepted; user arguments are not echoed.
func showHelp(args []string, output io.Writer) bool {
	if len(args) == 0 || len(args) == 1 && slices.Contains([]string{"-h", "--help", "help"}, args[0]) {
		printRootHelp(output)
		return true
	}
	helpArgs := args
	if len(args) > 3 && args[0] == "recordings" && slices.Contains([]string{"upload", "prepare", "get", "resume", "publish"}, args[1]) {
		// Existing recording commands consume args[2] as a positional value.
		// A complete invocation may legally name its source '-h' or '--help'.
		helpArgs = args[3:]
	}
	requested := helpRequested(helpArgs)
	if args[0] == "help" {
		args, requested = args[1:], true
	}
	if len(args) == 0 {
		return false
	}
	key := args[0]
	isGroup := false
	for _, group := range commandGroups {
		if group.name == key {
			isGroup = group.subcommands
			break
		}
	}
	if isGroup {
		if len(args) > 1 && args[1] != "-h" && args[1] != "--help" {
			key += " " + args[1]
		} else if len(args) == 1 {
			requested = true
		}
	}
	body, ok := commandHelp[key]
	if !requested || !ok {
		return false
	}
	fmt.Fprintln(output, "hhc "+key+" — "+body)
	if strings.Contains(key, " ") || key == "install" || key == "update" || key == "version" {
		fmt.Fprintln(output, "\n自動化：--json 輸出結構化結果；--no-input 不進行互動。")
		if strings.HasPrefix(key, "recordings ") && key != "recordings get" {
			if key != "recordings resume" {
				fmt.Fprintln(output, "  --operation-id UUID  手動操作可省略；自動化必須指定")
			}
			fmt.Fprintln(output, "  --timeout DURATION   操作期限，預設 4h\n  上傳／發布自動化須明確指定 --profile NAME；續傳沿用原操作 ID。")
		}
	}
	return true
}

func helpRequested(args []string) bool {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return false
		}
		if arg == "-h" || arg == "--help" {
			return true
		}
		name, _, inline := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		// These existing flags consume their next argv element even if it starts
		// with '-'. Match flag.FlagSet semantics; titles/scopes remain literal data.
		if strings.HasPrefix(arg, "-") && !inline && slices.Contains([]string{"profile", "client-id", "scope", "plan-hash", "number", "date", "file", "sha256", "subtitle", "issue-id", "locale", "asset-id", "hant-asset-id", "version", "title", "cover", "operation-id", "output", "timeout", "directory"}, name) {
			i++
		}
	}
	return false
}

var commandHelp = map[string]string{
	"bulletins upload-hans":          "hhc bulletins upload-hans --profile NAME --issue-id UUID --version CURRENT --hant-asset-id ID --number N --date YYYY-MM-DD --sha256 HASH --file PDF --title TITLE [--subtitle TEXT] [--preserve-historical-reading] [--dry-run]",
	"bulletins publish-hans":         "hhc bulletins publish-hans --profile NAME --issue-id UUID --version CURRENT --hant-asset-id ID --asset-id ID --number N --date YYYY-MM-DD --sha256 HASH [--preserve-historical-reading] [--dry-run]",
	"bulletins confirm-history":      "hhc bulletins confirm-history --profile NAME --issue-id UUID --locale zh-Hant|zh-Hans --version ONLINE --canonical-version CURRENT --revision LOCAL --layout-hash SHA256 --page-count COUNT",
	"bulletins release-history":      "hhc bulletins release-history --profile NAME --issue-id UUID --action review|convert|publish|withdraw [--locale zh-Hant|zh-Hans --revision LOCAL --content-hash SHA256 --layout-hash SHA256 --page-count COUNT --review-digest SHA256] --version HANT --canonical-version CURRENT --target-version HANS --sha256 PDF_SHA256 (--dry-run | --plan-hash SHA256)",
	"bulletins retry-history-layout": "hhc bulletins retry-history-layout --profile NAME --issue-id UUID --file DRAFT.json --history-plan-hash SHA256 --document-id UUID --layout-job-id UUID (--dry-run | --plan-hash SHA256)",
	"bulletins session":              "hhc bulletins session --profile NAME --json --no-input",
	"bulletins import-history":       "hhc bulletins import-history --profile NAME --issue-id UUID --file DRAFT.json (--dry-run | --plan-hash SHA256)",
	"bulletins retry-layout":         "hhc bulletins retry-layout --profile NAME --issue-id UUID --asset-id ID --version CURRENT --number N --date YYYY-MM-DD --sha256 HASH [--dry-run]",
	"bulletins extract-history":      "hhc bulletins extract-history --profile NAME --issue-id UUID --asset-id ID --version CURRENT --number N --date YYYY-MM-DD --sha256 HASH [--retry [--dry-run]]",
	"bulletins reading":              "hhc bulletins reading --profile NAME --issue-id UUID [--locale zh-Hant|zh-Hans]",
	"bulletins":                      "hhc bulletins upload | get | reading | publish | upload-hans | publish-hans | extract-history | import-history | confirm-history | release-history | retry-layout | retry-history-layout | session\n一般繁中週報與歷史簡中 PDF，僅限同工本人登入。",
	"bulletins upload":               "hhc bulletins upload --profile NAME --number N --date YYYY-MM-DD --sha256 HASH --file PDF --title TITLE [--subtitle TEXT] [--dry-run]",
	"bulletins get":                  "hhc bulletins get --profile NAME --issue-id UUID",
	"bulletins publish":              "hhc bulletins publish --profile NAME --number N --date YYYY-MM-DD --sha256 HASH --issue-id UUID --asset-id ASSET_ID --version 2",

	"auth": `帳號操作

  login   登入（一般帳號開啟瀏覽器）
  status  查看登入狀態
  logout  登出

查看範例：hhc auth login -h`,
	"auth login": `登入帳號

範例：hhc auth login --profile uploader

  --profile NAME       登入設定名稱，預設 default
  --scope SCOPES       空白分隔的權限；預設錄影 read、write、publish

服務身分：hhc auth login --service-principal --client-id ID --profile uploader
  --secret-stdin       從標準輸入讀取機密（自動化搭配 --no-input）
  請勿把機密放在指令參數。一般帳號使用 --json／--no-input 不會開啟瀏覽器。`,
	"auth status": `查看登入狀態

範例：hhc auth status --profile uploader

  --profile NAME       登入設定名稱，預設 default`,
	"auth logout": `登出並清除本機登入憑證

範例：hhc auth logout --profile uploader

  --profile NAME       登入設定名稱，預設 default
  服務身分登出不會撤銷組織中的服務憑證。`,
	"recordings": `錄影操作

  upload   轉檔並上傳，預設只建立草稿
  resume   繼續未完成的操作
  get      查看錄影狀態
  publish  發布錄影
  prepare  只轉檔，保留輸出、不上傳

查看範例：hhc recordings upload -h`,
	"recordings upload": `上傳錄影，預設只建立草稿

範例：hhc recordings upload "video.mp4" --prepare --title "聚會錄影" --profile uploader

  FILE／DIRECTORY      原始影片檔，或已準備好的 HLS 目錄
  --prepare            原始影片須加此參數，先轉檔再上傳
  --title TITLE        必填：錄影標題
  --cover PATH         選填：16:9 JPEG／PNG，最多 5 MiB；選用成功後才發布
  --profile NAME       登入設定名稱，預設 default
  --permanent          永久保留錄影；省略時套用預設保留期限
  --publish            上傳驗證完成後發布（需要 publish 權限）

原始影片不會修改；上傳 ready 後清除工具產生的 HLS。
Windows 只使用 NVIDIA NVENC，不會回退其他 GPU 或 CPU。
中斷後用 hhc recordings resume 操作ID --profile uploader。`,
	"recordings prepare": `只轉檔成 HLS，保留輸出、不需要登入

範例：hhc recordings prepare "video.mp4" --output "new-hls"

  FILE                 原始影片檔
  --output DIRECTORY   必填：尚不存在的輸出目錄

原始影片不會修改；此指令的 HLS 輸出不會自動刪除。
Windows 只使用 NVIDIA NVENC，不會回退其他 GPU 或 CPU。`,
	"recordings resume": `繼續未完成的操作，不建立另一份錄影

範例：hhc recordings resume 操作ID --profile uploader

  UUID                 必填：原操作 ID
  --profile NAME       上傳操作沿用原登入設定；本機轉檔不需要

使用同一台電腦、同一個 OS 使用者及原操作儲存目錄。
若原操作要求發布，續傳仍會執行原發布意圖。`,
	"recordings get": `查看錄影狀態

範例：hhc recordings get 錄影ID --profile uploader

  ID                   必填：錄影 ID（不是操作 ID）
  --profile NAME       登入設定名稱，預設 default`,
	"recordings publish": `發布已完成驗證的錄影

範例：hhc recordings publish 錄影ID --profile uploader

  ID                   必填：錄影 ID（不是操作 ID）
  --profile NAME       登入設定名稱，預設 default

需要 cms:recordings:publish 權限。`,
	"update": `更新受管理安裝

範例：hhc update

  --check              只檢查新版本，不安裝

請先結束其他 hhc 操作；不會強制中斷工作。
Portable 版本須先用 hhc install 建立受管理安裝。`,
	"install": `建立受管理安裝

範例：hhc install --directory "完整安裝路徑"

  --directory PATH     必填：完整路徑，目錄尚不存在、父目錄已存在

不需管理員權限，不會覆蓋目錄或自動修改 PATH。
安裝後把此目錄加入使用者 PATH，使用根目錄的 hhc。`,
	"version": `查看版本

範例：hhc version

  --self-check         同時驗證內附轉檔工具`,
}
