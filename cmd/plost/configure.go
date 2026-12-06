package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/plost-dev/plost/internal/plost"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

const driverKey = "PLOST_DATABASE_DRIVER"
const urlKey = "PLOST_DATABASE_URL"
const libraryKey = "PLOST_OPENDB_LIBRARY"

func runConfigure(envFile, dataDir string) error {
	w := setupWizard{input: bufio.NewReader(os.Stdin), output: os.Stdout}
	w.connectionURL = func() (string, error) {
		if value := os.Getenv(urlKey); value != "" {
			return value, nil
		}
		fd := int(os.Stdin.Fd())
		if !term.IsTerminal(fd) {
			return "", errors.New("请通过环境变量 PLOST_DATABASE_URL 提供 PostgreSQL 连接地址，或在交互终端填写")
		}
		fmt.Fprint(w.output, "PostgreSQL 连接地址（输入隐藏）\n> ")
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(w.output)
		if err != nil {
			return "", errors.New("未能读取 PostgreSQL 连接地址")
		}
		return string(b), nil
	}
	return w.configure(envFile, dataDir, os.Getenv(driverKey))
}

type setupWizard struct {
	input         *bufio.Reader
	output        io.Writer
	connectionURL func() (string, error)
}

func (w setupWizard) ask(label string) (string, error) {
	fmt.Fprint(w.output, label, "\n> ")
	line, err := w.input.ReadString('\n')
	if err != nil && (err != io.EOF || line == "") {
		return "", errors.New("设置已中止，未写入数据库选择")
	}
	return strings.TrimSpace(line), nil
}

func (w setupWizard) amount(label string, whole bool) (float64, error) {
	for {
		answer, err := w.ask(label)
		if answer == "" || err != nil {
			return 0, err
		}
		v, err := strconv.ParseFloat(answer, 64)
		if err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) && v > 0 && (!whole || v == math.Trunc(v)) {
			return v, nil
		}
		fmt.Fprintln(w.output, "请输入有效的正数，或按回车跳过。")
	}
}

func (w setupWizard) choose(label string, options map[string]string) (string, error) {
	for {
		v, err := w.ask(label)
		if err != nil {
			return "", err
		}
		if choice, ok := options[strings.ToLower(v)]; ok {
			return choice, nil
		}
		fmt.Fprintln(w.output, "请选择提示中的选项。")
	}
}

func (w setupWizard) configure(envFile, dataDir, envDriver string) error {
	if envFile == "" {
		return errors.New("请用 -env-file 指定要保存配置的文件")
	}
	if info, err := os.Lstat(envFile); err == nil && !info.Mode().IsRegular() {
		return errors.New("配置文件必须是普通文件")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if _, err := os.Stat(filepath.Join(dataDir, ".plost-postgres")); err == nil {
		return errors.New("所选目录已有 PostgreSQL 实例，请使用原有的数据库配置启动")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	old, err := os.ReadFile(envFile)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if hasDatabaseConfig(old) {
		return errors.New("此文件已有数据库配置，请使用现有配置启动；迁移请使用新的数据目录与配置文件")
	}
	_, err = os.Stat(filepath.Join(dataDir, "plost.db"))
	existingSQLite := err == nil
	if !existingSQLite && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	existingOpenDB := false
	for _, name := range []string{"plost.odb", ".plost-opendb"} {
		if _, err := os.Stat(filepath.Join(dataDir, name)); err == nil {
			existingOpenDB = true
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	fmt.Fprintln(w.output, "Plost 个人版数据库设置。网站传输流量与统计数据库的大小是两种不同的计量。")
	gb, err := w.amount("预计一年新增多少 GB 统计数据库（含索引）？未知请按回车。", false)
	if err != nil {
		return err
	}
	if gb == 0 {
		views, err := w.amount("预计一年有多少次页面浏览？请输入全年总次数，未知请按回车。", true)
		if err != nil {
			return err
		}
		if views > 0 {
			gb = views / 1e6 * 0.59
			fmt.Fprintf(w.output, "按每次浏览一条事件粗算，约 %.2f GB/年。样本为 200 万条事件约 1.18 GB，自定义事件、字段和索引会影响实际占用。\n", gb)
		}
	}
	writers, err := w.choose("是否预计高峰期持续大量写入，或多人同时查询大型报表？[y/N]", map[string]string{"": "no", "n": "no", "no": "no", "y": "yes", "yes": "yes"})
	if err != nil {
		return err
	}
	suggest := "opendb"
	if writers == "yes" || gb >= 50 {
		suggest = "postgres"
		fmt.Fprintln(w.output, "建议 PostgreSQL。向导以约 50 GB/年或较高读写并发作为运维选型参考。个人版当前仍使用一个 Plost 服务进程。")
	} else {
		fmt.Fprintln(w.output, "建议 OpenDB。单个服务进程直接使用本地文件，需要 OpenDB 原生库（"+plost.OpenDBSource+"）；不想准备原生库可以选 sqlite。")
	}
	if existingSQLite {
		fmt.Fprintln(w.output, "所选数据目录已有 SQLite 数据，请选择 sqlite 继续使用。更换数据库需要使用新的数据目录并显式迁移。")
		suggest = "sqlite"
	}
	if existingOpenDB {
		fmt.Fprintln(w.output, "所选数据目录已有 OpenDB 数据，请选择 opendb 继续使用。更换数据库需要使用新的数据目录并显式迁移。")
		suggest = "opendb"
	}
	driver, err := w.choose("选择存储 opendb、sqlite 或 postgres，回车使用 "+suggest+"。", map[string]string{"": suggest, "opendb": "opendb", "sqlite": "sqlite", "postgres": "postgres", "postgresql": "postgres"})
	if err != nil {
		return err
	}
	if strings.EqualFold(envDriver, "postgresql") {
		envDriver = "postgres"
	}
	if envDriver != "" && !strings.EqualFold(envDriver, driver) {
		return errors.New("运行环境中的 PLOST_DATABASE_DRIVER 与所选数据库不同，请先核对已有配置")
	}
	if existingSQLite && driver != "sqlite" {
		return errors.New("数据目录已有 SQLite 实例，请使用新的数据目录配置其他数据库")
	}
	if existingOpenDB && driver != "opendb" {
		return errors.New("数据目录已有 OpenDB 实例，请使用新的数据目录配置其他数据库")
	}
	settings := driverKey + "=" + driver + "\n"
	if driver == "postgres" {
		value, err := w.connectionURL()
		if err != nil {
			return err
		}
		u, err := url.Parse(value)
		if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || strings.Trim(u.Path, "/") == "" || u.Fragment != "" || strings.ContainsAny(value, "\"\\") || strings.IndexFunc(value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
			return errors.New("请输入含数据库名的单行 postgres:// 或 postgresql:// 地址，用户名或密码中的特殊字符请用百分号编码")
		}
		settings += urlKey + "=\"" + value + "\"\n"
	}
	if driver == "opendb" {
		found := plost.FindOpenDBLibrary()
		label := "OpenDB 原生库 " + plost.OpenDBLibraryName() + " 的绝对路径。"
		if found != "" {
			label += "回车使用程序旁边的 " + found + "。"
		} else {
			label += "还没有可以先回车跳过，启动前把它放到 plost 程序旁边，或用 -opendb-library 指定。"
		}
		value, err := w.ask(label)
		if err != nil {
			return err
		}
		if value != "" {
			info, statErr := os.Stat(value)
			if !filepath.IsAbs(value) || statErr != nil || !info.Mode().IsRegular() || strings.ContainsAny(value, "\"\\") || strings.IndexFunc(value, func(r rune) bool { return unicode.IsControl(r) }) >= 0 {
				return errors.New("请输入已存在的 OpenDB 原生库文件的绝对路径")
			}
			settings += libraryKey + "=\"" + value + "\"\n"
		}
	}
	if err := appendDatabaseConfig(envFile, settings); err != nil {
		return err
	}
	fmt.Fprintf(w.output, "已保存 %s 的选择。请使用相同的 -env-file 和 -data 参数正常启动程序。\n", driver)
	return nil
}

func hasDatabaseConfig(contents []byte) bool {
	for _, line := range strings.Split(string(contents), "\n") {
		name, _, assigned := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "export "), "=")
		if assigned && (strings.TrimSpace(name) == driverKey || strings.TrimSpace(name) == urlKey || strings.TrimSpace(name) == libraryKey) {
			return true
		}
	}
	return false
}

// Append under a lock and recheck the file after interactive input. Preserve its owner,
// comments and unrelated settings; protect credentials before writing any bytes.
func appendDatabaseConfig(path, settings string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX); err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("配置文件必须是普通文件")
	}
	old, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	if hasDatabaseConfig(old) {
		return errors.New("配置文件已有数据库选择，未覆盖")
	}
	if len(old) > 0 && old[len(old)-1] != '\n' {
		settings = "\n" + settings
	}
	if err := f.Chmod(0600); err != nil {
		return err
	}
	if _, err = f.WriteString(settings); err == nil {
		err = f.Sync()
	}
	if err != nil {
		if undo := f.Truncate(info.Size()); undo != nil {
			return errors.Join(err, undo)
		}
	}
	return err
}
