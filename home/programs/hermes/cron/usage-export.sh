# shellcheck shell=bash disable=SC2154
# The token-export job: appends the day's token and cache figures to the usage log. It never wakes
# the model (the last line is always the quiet gate), so it costs no tokens. A failure exits
# non-zero, which Hermes records against the job.
"$USAGE_EXPORT" >/dev/null || exit $?
echo '{"wakeAgent": false}'
