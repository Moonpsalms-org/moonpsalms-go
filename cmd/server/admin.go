package main

import (
	"bufio"
	"errors"
	"flag"
	"io"
	"strings"

	"github.com/sayafx/moonpsalms-go/internal/auth"
)

const serverUsage = "usage: server <serve|migrate|create-admin --username NAME [--password-stdin]>"
const adminUsage = "usage: server create-admin --username NAME: provide ADMIN_PASSWORD or --password-stdin, exclusively; password arguments are not accepted"

type adminCredentials struct{ username, password string }

func readAdminCredentials(args []string, input io.Reader, envPassword string) (adminCredentials, error) {
	flags := flag.NewFlagSet("create-admin", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	username := flags.String("username", "", "administrator username")
	stdin := flags.Bool("password-stdin", false, "read one password line from stdin")
	if err := flags.Parse(args); err != nil {
		return adminCredentials{}, errors.New(adminUsage)
	}
	if flags.NArg() != 0 || *username == "" || (*stdin && envPassword != "") || (!*stdin && envPassword == "") {
		return adminCredentials{}, errors.New(adminUsage)
	}
	password := envPassword
	if *stdin {
		line, err := bufio.NewReader(io.LimitReader(input, 130)).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return adminCredentials{}, errors.New("cannot read administrator password from stdin")
		}
		password = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	}
	normalized, err := auth.ValidateAdminCredentials(*username, password)
	if err != nil {
		return adminCredentials{}, err
	}
	return adminCredentials{username: normalized, password: password}, nil
}
