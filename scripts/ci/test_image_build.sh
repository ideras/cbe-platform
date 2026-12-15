#!/usr/bin/env bash
# `cbe-portalctl image check` and `image install` against the real Podman of this machine, for the releases of Podman the platform is tried with: CI runs
# it on one machine of each (decision D-CB-11). It makes what `image install` needs and nothing more, an account that holds the container runtime and an
# installation folder of its own, so no server has to be installed.
#
#   1. an author's check, as that account, builds everything twice from nothing (--reproducible), with SOURCE_DATE_EPOCH set. The two images are the same
#      with Podman 5.6 and later; an older one puts the name of the container of the build in every image, so there only their layers are;
#   2. root installs the image: root writes the folders of the build, and the account's Podman builds from them;
#   3. the image is what it should be: its dates, the files that were private, what its Containerfile mounted, and nothing left in /tmp;
#   4. installing the same files again gives the same image.
#
# The Containerfile mounts a file and a folder of the build (RUN --mount=type=bind), and the certificates that are lent to it: Podman opens a file that
# is mounted for writing, so it has to belong to the account that builds.
#
#   scripts/ci/test_image_build.sh      needs podman, uidmap, go, sudo without a password, and the network (alpine:3.20 from docker.io)
#
# It makes an account and removes it at the end. It runs only in a virtual machine, which CI's are: not on a computer somebody uses.
set -euo pipefail
if ! systemd-detect-virt --quiet --vm; then
  echo "$0 makes an account and runs as root: it is for a virtual machine that can be thrown away, and this is not one" >&2
  exit 1
fi
repo=$(cd "$(dirname "$0")/../.." && pwd)
account=cbe-ci-images
name=ci/podman
image=localhost/cbe-course/$name:latest
fail() { echo "FAILED: $*" >&2; exit 1; }

work=$(mktemp -d)
cleanup() {
  cd /
  if id "$account" >/dev/null 2>&1; then
    sudo -n loginctl disable-linger "$account" || true
    sudo -n systemctl stop "user@$(id -u "$account").service" || true
    sudo -n userdel --remove "$account" >/dev/null 2>&1 || true
  fi
  sudo -n rm -rf "$work"
}
trap cleanup EXIT

echo "== this machine: $(podman --version), buildah $(podman info --format '{{.Host.BuildahVersion}}')"
options=$(podman build --help)
if grep -q -- '--source-date-epoch' <<<"$options"; then newer=yes; else newer=no; fi
echo "its builder has --source-date-epoch: $newer"

inst=$work/inst
mkdir -p "$inst/bin" "$inst/etc"
(cd "$repo" && go build -o "$inst/bin/cbe-portalctl" ./cmd/cbe-portalctl && CGO_ENABLED=0 go build -o "$inst/bin/cbe-agent" ./cmd/cbe-agent)
printf 'INSTALL_DIR=%s\nWORKSPACE_ENABLED=yes\nRUNNER_USER=%s\n' "$inst" "$account" > "$inst/etc/cbe-portal.conf"
echo '{"images": {}}' > "$inst/etc/runner.json"

package=$work/course
mkdir -p "$package/image/support"
cat > "$package/image/Containerfile" <<'EOF'
FROM docker.io/library/alpine:3.20
ARG SOURCE_DATE_EPOCH=1
COPY private.txt /srv/private.txt
RUN --mount=type=bind,source=ca.crt,target=/run/host-ca.crt,ro test -s /run/host-ca.crt && echo "$SOURCE_DATE_EPOCH" > /srv/epoch
RUN --mount=type=bind,source=support/word,target=/run/word,ro cat /run/word > /srv/word-of-a-file
RUN --mount=type=bind,source=support,target=/mnt,ro cat /mnt/word > /srv/word-of-a-folder
EOF
echo "only its author reads it" > "$package/image/private.txt"
echo "mounted" > "$package/image/support/word"
chmod -R a+rX "$work"

# The account that builds: one that may have processes without a login, as `cbe-portalctl configure` makes the runner's.
sudo -n useradd --create-home --shell /bin/bash "$account"
sudo -n loginctl enable-linger "$account"
uid=$(id -u "$account")
for _ in $(seq 1 30); do [ -S "/run/user/$uid/bus" ] && break; sleep 1; done
# (CI's machines set XDG_CONFIG_HOME for every account, root's too, to a folder that only the account of the job can enter: podman looks there.)
as_root() { sudo -n env -u XDG_CONFIG_HOME "$@"; }
as_account() {
  (cd / && as_root runuser -u "$account" -- env HOME="/home/$account" XDG_RUNTIME_DIR="/run/user/$uid" DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/$uid/bus" "$@")
}
in_image() { as_account podman run --rm --network none --entrypoint /bin/sh "$image" -c "$1"; }

echo "== an author's check builds it twice from nothing"
as_account env SOURCE_DATE_EPOCH=1700000000 "$inst/bin/cbe-portalctl" image check "$package" --reproducible 2>&1 | tee "$work/check.log" || true
if [ "$newer" = yes ]; then
  grep -q '^It is reproducible' "$work/check.log" || fail "the two builds are not the same image"
else
  grep -q '^NOT REPRODUCIBLE: the two builds from nothing have the same layers and different configurations' "$work/check.log" || fail "the two builds do not have the same layers"
fi

# From here on the files are as an administrator may have them: private.
chmod 0600 "$package/image/private.txt" "$package/image/support/word"
echo "== root installs it in the account's storage"
as_root "$inst/bin/cbe-portalctl" image install "$name" "$package" 2>&1 | tee "$work/install.log"
grep -q "^Installed $name: $image" "$work/install.log" || fail "it was not installed"
first=$(as_account podman image inspect --format '{{.Id}}' "$image")

echo "== what is in the image"
[ "$(in_image 'cat /srv/epoch')" = 946684800 ] || fail "the Containerfile was not given the date"
[ "$(in_image 'stat -c %Y /srv/epoch /srv/private.txt' | sort -u)" = 946684800 ] || fail "the files of the image are not dated 2000-01-01"
[ "$(as_account podman image inspect --format '{{.Created.Unix}}' "$image")" = 946684800 ] || fail "the image is not dated 2000-01-01"
[ "$(in_image 'cat /srv/private.txt')" = "only its author reads it" ] || fail "the student cannot read a file that was private in the package"
[ "$(in_image 'cat /srv/word-of-a-file /srv/word-of-a-folder' | sort -u)" = mounted ] || fail "the mounted file and folder"
in_image '! test -s /run/host-ca.crt' || fail "the certificates that were lent to the build are in the image"
left=$(sudo -n find /tmp -maxdepth 1 -name 'cbe-image-check-*')
[ -z "$left" ] || fail "folders of the builds were left: $left"
echo "ok"

echo "== the same files again give the same image"
as_root "$inst/bin/cbe-portalctl" image install "$name" "$package" --replace > "$work/again.log" 2>&1 || { cat "$work/again.log"; fail "the second install"; }
[ "$(as_account podman image inspect --format '{{.Id}}' "$image")" = "$first" ] || fail "the second install gave another image"
echo "ok"
echo "PASSED with $(podman --version)"
