**What happened.** The deploy script ran as root and recreated `/srv/uploads`. The new folder belonged to root, but the application runs as `app`, so every write was denied.

**The fix.** Give the folder back to its user: `chown app:app /srv/uploads`.

**Why not `chmod 777`.** It works, but it lets any process on the machine change customer files.

**Prevention.** Run the deploy as the application user, and make it check `/health` before it finishes.
