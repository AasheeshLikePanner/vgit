package main

import (
	"errors"
	"flag"
	"fmt"

	"github.com/AasheeshLikePanner/vgit/repo"
)

func cmdClone(fs *flag.FlagSet, args []string) error {
	pos := parse(fs, args)
	if len(pos) != 2 {
		return errors.New("usage: vgit clone <repository folder> <new folder>")
	}
	source, err := repo.OpenRemote(pos[0])
	if err != nil {
		return err
	}
	if err := repo.Clone(source, pos[1]); err != nil {
		return err
	}
	fmt.Printf("cloned history into %s; use vgit relink to find your footage\n", pos[1])
	return nil
}

func cmdTransfer(local *repo.Repo, fs *flag.FlagSet, args []string, push bool) error {
	into := fs.String("into", "", "destination branch (default: same name)")
	label := fs.Bool("label", false, "transfer a label instead of a branch")
	pos := parse(fs, args)
	if len(pos) < 1 || len(pos) > 2 || *label && (len(pos) != 2 || *into != "") {
		return fmt.Errorf("usage: vgit %s <repository folder> [branch] [-into branch], or vgit %s <repository folder> <name> -label", fs.Name(), fs.Name())
	}
	remote, err := repo.OpenRemote(pos[0])
	if err != nil {
		return err
	}
	name := ""
	if len(pos) == 2 {
		name = pos[1]
	} else {
		name, _, err = local.S.Head()
		if err != nil {
			return err
		}
	}
	if *into == "" {
		*into = name
	}
	kind := "heads/"
	if *label {
		kind = "labels/"
	}
	src, dst := remote, local
	if push {
		src, dst = local, remote
	}
	h, err := dst.SyncRef(src, kind+name, kind+*into)
	if err != nil {
		return err
	}
	fmt.Printf("%s now at %s (%s)\n", *into, short(h), dst.S.Root)
	return nil
}
