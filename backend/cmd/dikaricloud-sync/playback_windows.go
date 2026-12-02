package main

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const playbackKey = `Software\Classes\*\shell\Dikaricloud.Play`

// Read only placeholder metadata. Opening its default stream can hydrate the whole video.
func streamPlaybackURL(server, root, target string) (string, error) {
	c, err := newClient(server)
	if err != nil {
		return "", err
	}
	defer c.http.CloseIdleConnections()
	state, err := readStreamItemMetadata(root, target)
	if err != nil {
		return "", err
	}
	var item record
	if !state.InSync || json.Unmarshal(state.Identity, &item) != nil || item.Folder || item.ID == "" || !validHash(item.Hash) {
		return "", errors.New("Tunggu sampai video tersinkron sebelum memutar salinan di Drive.")
	}
	return c.base + "/drive?video=" + url.QueryEscape(item.ID), nil
}

func (i installation) playbackMenu(parent registry.Key, key, root, location string) error {
	if root == "" {
		for _, path := range []string{key + `\command`, key} {
			if err := registry.DeleteKey(parent, path); err != nil && !errors.Is(err, registry.ErrNotExist) {
				return err
			}
		}
		return nil
	}
	verb, _, err := registry.CreateKey(parent, key, registry.SET_VALUE|registry.CREATE_SUB_KEY)
	if err != nil {
		return err
	}
	defer verb.Close()
	// Explorer can display the same item by its NTFS path or assigned drive letter.
	prefix := func(path string) string { return `System.ItemPathDisplay:~<"` + strings.TrimRight(path, `\`) + `\"` }
	applies := prefix(root)
	if location != root {
		applies += " OR " + prefix(location)
	}
	if err := errors.Join(verb.SetStringValue("", "Putar streaming di Dikaricloud"), verb.SetStringValue("AppliesTo", "System.Kind:=video AND ("+applies+")"), verb.SetStringValue("MultiSelectModel", "Single")); err != nil {
		return err
	}
	command, _, err := registry.CreateKey(verb, "command", registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer command.Close()
	return command.SetStringValue("", `"`+i.exe()+`" play-explorer "%1"`)
}
