#!/bin/sh
# Asks the LeetOps that opened this shell to run a command, and shows the answer.
dir=${0%/*}
answer=$dir/$$
mkfifo "$answer" || exit 1
trap 'rm -f "$answer"' EXIT
trap 'echo "$$ end" >"$dir/requests"; exit 130' INT TERM HUP
echo "$$ run $*" >"$dir/requests"
while :; do
    { IFS= read -r state; cat; } <"$answer"
    case $state in
        ask)
            if IFS= read -r line; then
                printf '%s in %s\n' "$$" "$line" >"$dir/requests"
            else
                echo "$$ end" >"$dir/requests"
            fi
            ;;
        *) exit "${state:-1}" ;;
    esac
done
