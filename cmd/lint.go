// Copyright Elasticsearch B.V. and/or licensed to Elasticsearch B.V. under one
// or more contributor license agreements. Licensed under the Elastic License;
// you may not use this file except in compliance with the Elastic License.

package cmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/elastic/elastic-package/internal/cobraext"
	"github.com/elastic/elastic-package/internal/docs"
	"github.com/elastic/elastic-package/internal/files"
	"github.com/elastic/elastic-package/internal/install"
	"github.com/elastic/elastic-package/internal/logger"
	"github.com/elastic/elastic-package/internal/packages"
	"github.com/elastic/elastic-package/internal/validation"
)

const lintLongDescription = `Use this command to validate the contents of a package using the package specification (see: https://github.com/elastic/package-spec).

The command ensures that the package is aligned with the package spec and the README file is up-to-date with its template (if present).

For packages that declare required input packages ("requires.input" in manifest.yml), the sections of the README generated from those packages ({{ fields }} and {{ inputDocs }}) can't be verified without building the package, so lint only checks the rest of the README. Run "elastic-package check" to verify them: it builds the package and fails if the regenerated README differs from the committed one.

When the package is in a package group directory (a directory with a "group.yml" file), the command also validates the group. Run from the group directory, it validates only the group. For details on package groups, see the [HOWTO guide](https://github.com/elastic/elastic-package/blob/main/docs/howto/package_groups.md).`

func setupLintCommand() *cobraext.Command {
	cmd := &cobra.Command{
		Use:   "lint",
		Short: "Lint the package",
		Long:  lintLongDescription,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			groupRoot, isGroup, err := workDirGroupRoot()
			if err != nil {
				return err
			}
			if isGroup {
				// A group directory is not a package: only the group is linted.
				err = lintGroup(cmd, groupRoot)
			} else {
				err = cobraext.ComposeCommandActions(cmd, args,
					lintCommandAction,
					validateSourceCommandAction,
					validateGroupCommandAction,
					validateTLSHelperIndentAction,
				)
			}
			if err != nil {
				return err
			}
			cmd.Println("Done")
			return nil
		},
	}

	return cobraext.NewCommand(cmd, cobraext.ContextPackage)
}

func lintCommandAction(cmd *cobra.Command, args []string) error {
	cmd.Println("Lint the package")

	repositoryRoot, err := files.FindRepositoryRoot()
	if err != nil {
		return fmt.Errorf("locating repository root failed: %w", err)
	}
	defer repositoryRoot.Close()

	packageRoot, err := packages.MustFindPackageRoot()
	if err != nil {
		return fmt.Errorf("package root not found: %w", err)
	}

	appConfig, err := install.Configuration()
	if err != nil {
		return fmt.Errorf("can't load configuration: %w", err)
	}

	readmeFiles, err := docs.AreReadmesUpToDate(repositoryRoot, packageRoot, appConfig.SchemaURLs())
	if err != nil {
		for _, f := range readmeFiles {
			if !f.UpToDate {
				cmd.Printf("%s is outdated. Rebuild the package with 'elastic-package build'\n%s", f.FileName, f.Diff)
			}
			if f.Error != nil {
				cmd.Printf("check if %s is up-to-date failed: %s\n", f.FileName, f.Error)
			}
		}
		return fmt.Errorf("checking readme files are up-to-date failed: %w", err)
	}
	return nil
}

func validateTLSHelperIndentAction(cmd *cobra.Command, args []string) error {
	packageRoot, err := packages.MustFindPackageRoot()
	if err != nil {
		return fmt.Errorf("package root not found: %w", err)
	}
	if err := validation.ValidateTLSHelperIndent(packageRoot); err != nil {
		return fmt.Errorf("linting TLS helpers failed: %w", err)
	}
	return nil
}

func validateSourceCommandAction(cmd *cobra.Command, args []string) error {
	packageRoot, err := packages.FindPackageRoot()
	if err != nil {
		return fmt.Errorf("locating package root failed: %w", err)
	}
	errs, skipped := validation.ValidateSourceFromPath(packageRoot)
	if skipped != nil {
		logger.Infof("Skipped errors: %v", skipped)
	}
	if errs != nil {
		return fmt.Errorf("linting package failed: %w", errs)
	}
	return nil
}

// validateGroupCommandAction validates the group the package belongs to, if any.
// The package's validation.yml does not apply to the group.
func validateGroupCommandAction(cmd *cobra.Command, args []string) error {
	repositoryRoot, err := files.FindRepositoryRoot()
	if err != nil {
		return fmt.Errorf("locating repository root failed: %w", err)
	}
	defer repositoryRoot.Close()

	packageRoot, err := packages.FindPackageRoot()
	if err != nil {
		return fmt.Errorf("locating package root failed: %w", err)
	}
	groupRoot, found, err := packages.FindParentGroup(repositoryRoot.Name(), packageRoot)
	if err != nil {
		return fmt.Errorf("looking for the package group failed: %w", err)
	}
	if !found {
		return nil
	}
	return lintGroup(cmd, groupRoot)
}

func lintGroup(cmd *cobra.Command, groupRoot string) error {
	cmd.Printf("Lint the package group (path: %s)\n", groupRoot)
	if err := validation.ValidateGroupFromPath(groupRoot); err != nil {
		return fmt.Errorf("linting package group failed: %w", err)
	}
	return nil
}

// workDirGroupRoot returns the working directory, and whether it is the root of
// a group of packages. Subdirectories of a group are not group roots.
func workDirGroupRoot() (string, bool, error) {
	workDir, err := os.Getwd()
	if err != nil {
		return "", false, fmt.Errorf("locating working directory failed: %w", err)
	}
	isGroup, err := packages.IsGroupDirectory(workDir)
	if err != nil {
		return "", false, fmt.Errorf("checking group directory failed: %w", err)
	}
	return workDir, isGroup, nil
}
