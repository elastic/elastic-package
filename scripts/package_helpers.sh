#!/usr/bin/env bash

# is_package_group succeeds when the directory is the root of a group of
# packages: it has a group.yml file and no manifest.yml file. Same rule as
# packages.IsGroupDirectory in internal/packages/group.go.
is_package_group() {
  local dir="${1%/}"
  [[ -f "${dir}/group.yml" && ! -f "${dir}/manifest.yml" ]]
}

# list_package_dirs prints the given package directories, one per line and
# ending with a slash. A group directory is not a package: it is replaced by
# the directories of its member packages. The body runs in a subshell, so
# turning off xtrace to keep CI logs short does not change the caller's options.
list_package_dirs() {
  (
    set +x
    local dir member
    for dir in "$@"; do
      dir="${dir%/}/"
      if ! is_package_group "${dir}"; then
        echo "${dir}"
        continue
      fi
      for member in "${dir}"*/; do
        if [[ -f "${member}manifest.yml" ]]; then
          echo "${member}"
        fi
      done
    done
  )
}

# package_test_type prints the test type of a package directory: the name of
# the directory right below test/packages (e.g. parallel or groups). Like
# list_package_dirs, it turns off xtrace in a subshell.
package_test_type() {
  (
    set +x
    local path="${1#test/packages/}"
    echo "${path%%/*}"
  )
}
