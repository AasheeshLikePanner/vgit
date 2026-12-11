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
		return errors.New("usage: vgit clone <repository folder or HTTPS URL> <new folder>")
	}
	remote, err := openHostedRemote(pos[0])
	if err != nil {
		return err
	}
	var source *repo.Repo
	if remote != nil {
		src, cleanup, err := remote.fetch("")
		if err != nil {
			return err
		}
		defer cleanup()
		source = src
	} else {
		source, err = repo.OpenRemote(pos[0])
		if err != nil {
			return err
		}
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
		return fmt.Errorf("usage: vgit %s <repository folder or HTTPS URL> [branch] [-into branch], or vgit %s <repository> <name> -label", fs.Name(), fs.Name())
	}
	hosted, err := openHostedRemote(pos[0])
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
	from, to := kind+name, kind+*into
	if hosted != nil {
		if push {
			h, err := hosted.push(local, from, to)
			if err == nil {
				fmt.Printf("%s now at %s (%s)\n", *into, short(h), pos[0])
			}
			return err
		}
		remote, cleanup, err := hosted.fetch(from)
		if err != nil {
			return err
		}
		defer cleanup()
		h, err := local.SyncRef(remote, from, to)
		if err == nil {
			fmt.Printf("%s now at %s (%s)\n", *into, short(h), local.S.Root)
		}
		return err
	}
	remote, err := repo.OpenRemote(pos[0])
	if err != nil {
		return err
	}
	src, dst := remote, local
	if push {
		src, dst = local, remote
	}
	h, err := dst.SyncRef(src, from, to)
	if err != nil {
		return err
	}
	fmt.Printf("%s now at %s (%s)\n", *into, short(h), dst.S.Root)
	return nil
}
