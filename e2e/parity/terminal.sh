#!/bin/sh
stty -echo
printf 'ready\n'
read -r input
printf '%s\n' "$input"
exit 7
