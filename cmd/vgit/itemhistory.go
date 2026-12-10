package main

import (
	"errors"
	"flag"
	"fmt"
	"time"

	"github.com/AasheeshLikePanner/vgit/repo"
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

func printItemVersion(v repo.ItemVersion) {
	fmt.Printf("%s  %s  %s  %s\n", short(v.Hash), v.Time.Local().Format(time.DateTime), v.Author, v.Message)
	for _, c := range v.Changes {
		fmt.Printf("  %8s  %s\n", fmtSecs(c.At), c.Describe())
	}
}

func cmdBlame(r *repo.Repo, fs *flag.FlagSet, asJSON *bool, args []string) error {
	pos := parse(fs, args)
	if len(pos) < 1 || len(pos) > 2 {
		return errors.New("usage: vgit blame <item-id> [version] [-json]; vgit show lists item IDs")
	}
	rev := "HEAD"
	if len(pos) == 2 {
		rev = pos[1]
	}
	version, err := r.BlameItem(rev, tl.ItemID(pos[0]))
	if err != nil {
		return err
	}
	out(*asJSON, version, func() { printItemVersion(version) })
	return nil
}
