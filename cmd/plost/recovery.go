package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/plost-dev/plost/internal/plost"
	"golang.org/x/term"
)

func readRecoveryPassword(in io.Reader, out io.Writer, isTTY bool, fd int) (string, error) {
	if isTTY {
		fmt.Fprint(out, "请输入新密码（8 个字符以上，输入隐藏）：")
		first, err := term.ReadPassword(fd)
		fmt.Fprintln(out)
		if err != nil {
			return "", errors.New("未能读取密码")
		}
		fmt.Fprint(out, "请再次输入新密码：")
		second, err := term.ReadPassword(fd)
		fmt.Fprintln(out)
		if err != nil {
			return "", errors.New("未能读取密码")
		}
		if string(first) != string(second) {
			return "", errors.New("两次输入的密码不一致")
		}
		return string(first), nil
	}
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && (!errors.Is(err, io.EOF) || line == "") {
		return "", errors.New("未能从标准输入读取新密码")
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func runResetPassword(cfg plost.Config) error {
	fd := int(os.Stdin.Fd())
	password, err := readRecoveryPassword(os.Stdin, os.Stdout, term.IsTerminal(fd), fd)
	if err != nil {
		return err
	}
	email, err := plost.ResetAdminPassword(cfg, password)
	if err != nil {
		return err
	}
	fmt.Printf("已重置管理员 %s 的密码，所有现有登录会话已失效。\n", email)
	return nil
}

func runDisable2FA(cfg plost.Config) error {
	email, err := plost.DisableAdmin2FA(cfg)
	if err != nil {
		return err
	}
	fmt.Printf("已关闭管理员 %s 的两步验证并清除恢复码，所有现有登录会话已失效。\n", email)
	return nil
}
