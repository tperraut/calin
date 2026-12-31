#!/bin/sh
# Stands in for `podman` in the browser checks and the server's tests, copied into a folder of its
# own. Each file of held/ is a container: its name is the full id, and it sets session, name and rm
# (true when started with --rm). Every call is a line of calls.
cd "${0%/*}" || exit 1
echo "$*" >> calls
case "$1 $2" in
  "container ls") ls held ;;
  "container rm") rm "held/$4" ;;
  "container inspect")
    shift 2
    separator='['
    for id; do
      . "./held/$id"
      printf '%s{"Id":"%s","Name":"%s","Config":{"Image":"docker.io/library/postgres:17-alpine","Labels":{"calin.session":"%s"}},"State":{"Running":true},"HostConfig":{"AutoRemove":%s}}' \
        "$separator" "$id" "$name" "$session" "$rm"
      separator=,
    done
    echo ']' ;;
  *) exit 125 ;;
esac
