package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"calin/internal/install"
	"calin/internal/secret"
	"calin/internal/text"
)

func layout(builder *install.Builder, inv invocation) {
	for name, field := range map[string]**string{"user": &builder.User, "data-dir": &builder.DataDir, "binary": &builder.Binary} {
		if value, ok := inv.lookup(name); ok {
			*field = &value
		}
	}
	if value, ok := inv.lookup("port"); ok {
		port, _ := text.Uint16(value)
		builder.Port = &port
	}
	builder.ExtraDirs = inv.values["repos-dir"]
}

func installServer(_ context.Context, inv invocation, _ instance, stdout io.Writer) error {
	builder := install.Builder{
		Domain: inv.one("domain"), Issuer: inv.one("issuer"), ClientID: inv.one("client-id"),
		AllowedUsers: inv.values["allow"],
	}
	if path, ok := inv.lookup("client-secret-file"); ok {
		value, err := clientSecret(path)
		if err != nil {
			return caused{"cannot read the client secret from " + path, err}
		}
		builder.ClientSecret = &value
	}
	layout(&builder, inv)
	input, err := builder.Build()
	if err != nil {
		return fmt.Errorf("the installation cannot be planned:\n%w", err)
	}
	staging := "calin-install"
	if value, ok := inv.lookup("staging"); ok {
		staging = value
	}
	if staging, err = absolute(staging); err != nil {
		return err
	}
	plan, err := install.InstallPlan(input, staging)
	if err != nil {
		return err
	}
	if err := writeStaging(staging, plan.Files); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "Wrote %d files to %s:\n", len(plan.Files), staging)
	for _, file := range plan.Files {
		_, _ = fmt.Fprintf(stdout, "  %s  ->  %s\n", file.StagingName, file.Target)
	}
	_, _ = fmt.Fprintf(stdout, "\nNothing on this machine was changed. To install, run these in order:\n\n%s", install.RenderSteps(plan.Steps))
	_, _ = fmt.Fprintf(stdout, "\nThen verify with: calin server check --domain %s --issuer %s\n", input.Domain(), input.Issuer())
	return nil
}

func clientSecret(path string) (secret.Secret, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return secret.Secret{}, errors.New(text.OSError(err))
	}
	if !utf8.Valid(data) {
		return secret.Secret{}, errors.New("stream did not contain valid UTF-8")
	}
	return secret.New(strings.TrimRight(string(data), "\r\n")), nil
}

// writeStaging keeps the folder private: the environment file holds the client secret.
func writeStaging(staging string, files []install.PlannedFile) error {
	if err := os.MkdirAll(staging, 0o700); err != nil {
		return caused{"cannot create " + staging, errors.New(text.OSError(err))}
	}
	for _, file := range files {
		path := filepath.Join(staging, file.StagingName)
		mode := os.FileMode(0o644)
		if file.Sensitive {
			mode = 0o600
		}
		if err := os.WriteFile(path, []byte(file.Content()), mode); err != nil {
			return caused{"cannot write " + path, errors.New(text.OSError(err))}
		}
	}
	return nil
}

func checkServer(ctx context.Context, inv invocation, _ instance, stdout io.Writer) error {
	return checkWith(ctx, inv, stdout, func(ctx context.Context, target install.CheckTarget) install.CheckReport {
		return install.RunChecks(ctx, target, install.SystemProbes{})
	})
}

// checkWith checks the installation the flags describe with the report probe makes, and fails
// when it is not usable.
func checkWith(ctx context.Context, inv invocation, stdout io.Writer, probe func(context.Context, install.CheckTarget) install.CheckReport) error {
	builder := install.Builder{Domain: inv.one("domain"), Issuer: inv.one("issuer")}
	layout(&builder, inv)
	target, err := builder.BuildCheckTarget()
	if err != nil {
		return fmt.Errorf("the installation cannot be checked:\n%w", err)
	}
	report := probe(ctx, target)
	_, _ = io.WriteString(stdout, report.String())
	switch report.Usability() {
	case install.Usable:
	case install.Unknown:
		_, _ = io.WriteString(stdout, "\nSome checks could not run from here; nothing that ran failed.\n")
	case install.NotUsable:
		return errors.New("the installation is not usable yet")
	}
	return nil
}

func uninstallServer(_ context.Context, inv invocation, _ instance, stdout io.Writer) error {
	// The steps depend only on the layout; the sign-in fields are required and do not appear.
	builder := install.Builder{
		Domain: "calin.invalid", Issuer: "https://issuer.invalid/", ClientID: "unused",
		AllowedUsers: []string{"unused@calin.invalid"},
	}
	layout(&builder, inv)
	input, err := builder.Build()
	if err != nil {
		return fmt.Errorf("the layout is not valid:\n%w", err)
	}
	_, _ = fmt.Fprintf(stdout, "Nothing is removed for you. To uninstall, run:\n\n%s", install.Uninstall(input))
	return nil
}
