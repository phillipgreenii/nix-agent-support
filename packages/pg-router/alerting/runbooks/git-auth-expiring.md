# pg-router git auth certificate expires within 2 hours (by resource)

## What it means

a pg-router git auth certificate has under 2 hours left.

pg*router_resource_reading (unit s_left) for the git_auth*\* resource in this alert's resource label stayed under 7200 seconds (2 hours) for 5 minutes: the ssh certificate is about to lapse, or the sensor cannot establish it (reading 0).

## Where to check

- pg*router_resource_reading (unit s_left) for the git_auth*\* resource in this alert's resource label stayed under 7200 seconds (2 hours) for 5 minutes: the ssh certificate is about to lapse, or the sensor cannot establish it (reading 0).
- Renew the certificate by hand now (log in with the step CLI, then check ssh-add -L and pg-router level list); renewal is never automated for an unattended caller.

## Possible causes

- At under 30 minutes the resource turns UNAVAILABLE and every role requiring it is blocked.

## Resolution

Remove the cause found above. The alert resolves on its own once the condition stops holding and `keep_firing_for` (10m) has passed.
