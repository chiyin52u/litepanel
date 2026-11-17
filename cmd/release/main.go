// Command release cleans dist/ and rebuilds the Linux release archives.
//
//	go run ./cmd/release
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("release", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	root, err := findRepoRoot()
	if err != nil {
		return err
	}
	dist := distDir(root)
	fmt.Println()
	fmt.Println(" LitePanel 打包发行")
	fmt.Println(" - 清理 dist 里的旧发行包")
	fmt.Println(" - 交叉编译 linux/amd64 与 linux/arm64")
	fmt.Println(" - 打成 tar.gz，并写入 SHA256SUMS")
	fmt.Println()
	removed, err := cleanDist(dist)
	if err != nil {
		return err
	}
	if len(removed) == 0 {
		fmt.Println("没有旧的发行文件")
	} else {
		fmt.Println("已清理:")
		for _, name := range removed {
			fmt.Println(" -", name)
		}
	}
	fmt.Println()
	names, err := pack(root, dist)
	if err != nil {
		return err
	}
	fmt.Println()
	fmt.Println("发行文件:")
	for _, name := range names {
		fmt.Println(" -", name)
	}
	return nil
}
