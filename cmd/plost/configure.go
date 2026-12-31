package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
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

const dailyPVThreshold = 10000

var groupedPV = regexp.MustCompile(`^[0-9]{1,3}(,[0-9]{3})+$`)

func (w setupWizard) recommend() (string, error) {
	fmt.Fprintln(w.output, "第 1 步 · 预计日均浏览量")
	fmt.Fprintln(w.output, "日均 PV 不超过 10,000 推荐 OpenDB，超过 10,000 推荐 PostgreSQL。")
	for {
		answer, err := w.ask("所有网站平均每天的页面浏览次数（PV）合计是多少？不确定可直接回车。")
		if err != nil {
			return "", err
		}
		if answer == "" {
			return "opendb", nil
		}
		if groupedPV.MatchString(answer) {
			answer = strings.ReplaceAll(answer, ",", "")
		}
		pv, e := strconv.ParseUint(answer, 10, 64)
		if e != nil {
			fmt.Fprintln(w.output, "请输入非负整数，例如 10000。")
			continue
		}
		if pv > dailyPVThreshold {
			return "postgres", nil
		}
		return "opendb", nil
	}
}

func validPostgresURL(value string) bool {
	u, err := url.Parse(value)
	return err == nil && (u.Scheme == "postgres" || u.Scheme == "postgresql") && strings.Trim(u.Path, "/") != "" && u.Fragment == "" && !strings.ContainsAny(value, "\"\\") && strings.IndexFunc(value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) < 0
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
	fmt.Fprintln(w.output, "Plost 个人版 · 安装向导")
	if existingSQLite && existingOpenDB {
		return errors.New("目录中存在多种数据库，请核对原有数据目录")
	}
	var suggest string
	switch {
	case existingSQLite:
		suggest = "sqlite"
	case existingOpenDB:
		suggest = "opendb"
	default:
		suggest, err = w.recommend()
		if err != nil {
			return err
		}
	}
	fmt.Fprintln(w.output, "\n第 2 步 · 选择数据库")
	if existingSQLite || existingOpenDB {
		fmt.Fprintln(w.output, "已检测到已有数据，只能沿用原数据库。切换引擎需要新目录并显式迁移。")
	}
	for i, option := range []struct{ key, name, note string }{
		{"opendb", "OpenDB（自研）", "本地文件，需要配套原生库"},
		{"postgres", "PostgreSQL", "需要已创建的专用数据库和连接地址"},
		{"sqlite", "SQLite", "内置的本地数据库"},
	} {
		badge := ""
		if option.key == suggest {
			badge = "（推荐）"
			if existingSQLite || existingOpenDB {
				badge = "（已有实例）"
			}
		}
		fmt.Fprintf(w.output, "  %d. %s%s  %s\n", i+1, option.name, badge, option.note)
	}
	driver, err := w.choose("请输入编号或名称，回车使用 "+suggest+"。", map[string]string{"": suggest, "1": "opendb", "2": "postgres", "3": "sqlite", "opendb": "opendb", "sqlite": "sqlite", "postgres": "postgres", "postgresql": "postgres"})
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
	fmt.Fprintln(w.output, "\n第 3 步 · 保存数据库配置")
	settings := driverKey + "=" + driver + "\n"
	if driver == "postgres" {
		value, err := w.connectionURL()
		if err != nil {
			return err
		}
		if !validPostgresURL(value) {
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
