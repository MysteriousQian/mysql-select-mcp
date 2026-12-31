package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"mysql-readonly-mcp/internal/config"
	"mysql-readonly-mcp/internal/database"
	"mysql-readonly-mcp/internal/server"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const version = "3.3.0"

func run() error {
	showVersion := flag.Bool("version", false, "输出版本并退出")
	project := flag.String("project", "", "仅开放指定项目的连接")
	path := flag.String("config", "", "指定连接配置文件，默认查找程序旁的 connections.json")
	site := flag.String("site", "", "要检查的连接名、别名或项目/连接")
	testConfig := flag.Bool("check", false, "检查指定连接的只读权限和表可见性")
	list := flag.Bool("list", false, "列出项目、连接名、别名和时区，不连接数据库")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return nil
	}
	explicitProject := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "project" {
			explicitProject = true
		}
	})
	badProject := explicitProject && !config.ValidProjectName(*project)
	if flag.NArg() != 0 || badProject || (*list && *testConfig) || (*site != "" && !*testConfig) {
		return errors.New("参数错误，请使用 -h 查看帮助")
	}
	store, err := config.NewStore(*path, *project)
	if err != nil {
		return err
	}
	switch {
	case *list:
		all, err := store.List()
		if err != nil {
			return err
		}
		if len(all) == 0 {
			fmt.Println(config.ErrNoConnections)
			return nil
		}
		fmt.Println("项目/连接\tUTC 偏移\t别名")
		for _, c := range all {
			fmt.Printf("%s\t%s\t%s\n", c.Ref, c.UTCOffset, strings.Join(c.Aliases, ", "))
		}
		return nil
	case *testConfig:
		c, err := store.Resolve(*site)
		if err != nil {
			return err
		}
		if err = database.Check(context.Background(), c); err != nil {
			return err
		}
		fmt.Println("已通过 MySQL 只读检查，连接", c.Ref())
		return nil
	default:
		return server.New(store, version).Run(context.Background(), &mcp.StdioTransport{})
	}
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, database.LocalMessage(err))
		os.Exit(1)
	}
}
