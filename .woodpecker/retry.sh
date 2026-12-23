#!/bin/sh
# Runs a command again when it fails, as one that downloads does when its
# connection is cut: retry.sh COMMAND [ARG...]. RETRY_TIMES runs at most (3),
# RETRY_DELAY seconds before the second (5), twice as many before each next.
# The exit code is that of the last run. Only for commands that may be run
# again after half of them was done; never for tests, whose failures it hides.
times="${RETRY_TIMES:-3}"
delay="${RETRY_DELAY:-5}"
run=1
while true; do
  "$@" && exit 0
  code=$?
  if [ "$run" -ge "$times" ]; then
    echo "retry: '$*' failed $run times, exit code $code" >&2
    exit "$code"
  fi
  echo "retry: '$*' failed, exit code $code: run $((run + 1)) of $times in ${delay}s" >&2
  sleep "$delay"
  delay=$((delay * 2))
  run=$((run + 1))
done
