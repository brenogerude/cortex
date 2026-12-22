#!/usr/bin/env bash
# Runs TestRealMachine on a throwaway Debian disk (amd64, GRUB, UEFI) and
# starts a virtual machine from it (Docker needed): the flags on trial are
# there for one start and gone in the next, and the kept ones stay.
set -euo pipefail
cd "$(dirname "$0")/../.."
name="cortex-test-kernel-$$"
bin="$(mktemp -d)"
clean() {
  docker exec "$name" bash -c '. /disk.sh; down' >/dev/null 2>&1 || true
  docker rm -f "$name" "$name-vm" >/dev/null 2>&1 || true
  docker volume rm "$name" >/dev/null 2>&1 || true
  rm -r "$bin"
}
trap clean EXIT
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go test -c -o "$bin/kernel.test" ./internal/kernel

# GRUB skips a system on loop0 to loop9.
cat > "$bin/disk.sh" <<'EOF'
d=/dev/loop40 e=/dev/loop41
up() {
  [ -b $d ] || mknod $d b 7 40; [ -b $e ] || mknod $e b 7 41
  losetup $d /vm/disk; losetup $e /vm/esp
  mkdir -p /root-disk; mount $d /root-disk; mkdir -p /root-disk/{esp,proc,sys,dev}
  mount $e /root-disk/esp; mount -t proc proc /root-disk/proc; mount --bind /sys /root-disk/sys; mount --bind /dev /root-disk/dev
}
down() { umount /root-disk/{dev,sys,proc,esp} /root-disk; losetup -d $d $e; }
step() { chroot /root-disk sudo -u cortex env CORTEX_TEST_STEP="$1" /kernel.test -test.run TestRealMachine -test.v; }
EOF
cat > "$bin/make.sh" <<'EOF'
set -euo pipefail
. /disk.sh
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq >/dev/null
apt-get install -y -qq --no-install-recommends sudo kmod initramfs-tools zstd linux-image-amd64 grub-efi-amd64 dosfstools e2fsprogs >/dev/null 2>&1
# Not "quiet": it hides the line the test reads.
printf 'GRUB_DEFAULT=0\nGRUB_TIMEOUT=1\nGRUB_DISTRIBUTOR=Debian\nGRUB_CMDLINE_LINUX_DEFAULT=system.flag=1\nGRUB_CMDLINE_LINUX="console=ttyS0"\nGRUB_TERMINAL=console\n' > /etc/default/grub
useradd --system --user-group cortex
echo 'cortex ALL=(ALL:ALL) NOPASSWD: ALL' > /etc/sudoers.d/cortex; chmod 440 /etc/sudoers.d/cortex
install -d -o cortex /srv/kernel
truncate -s 2500M /vm/disk; truncate -s 64M /vm/esp
mkfs.ext4 -q /vm/disk; mkfs.vfat /vm/esp >/dev/null
up
tar -C / --one-file-system --exclude=./vm --exclude=./root-disk --exclude=./proc --exclude=./sys --exclude=./dev -cf - . | tar -C /root-disk -xf -
chroot /root-disk grub-install --target=x86_64-efi --efi-directory=/esp --removable --no-nvram >/dev/null 2>&1
chroot /root-disk update-grub >/dev/null 2>&1
# modinfo asks for the running kernel, and that is not the one on this disk.
ln -s "$(ls /root-disk/lib/modules)" "/root-disk/lib/modules/$(uname -r)"
step trial
down
EOF
# start NAME: the kernel command line of the next start, whose power is then cut.
cat > "$bin/start.sh" <<'EOF'
: > /vm/log
qemu-system-x86_64 -M q35 -bios /usr/share/ovmf/OVMF.fd -m 1024 -nic none -display none -monitor none -serial file:/vm/log \
  -drive file=/vm/esp,format=raw,if=virtio -drive file=/vm/disk,format=raw,if=virtio >/vm/err 2>&1 & p=$!
for _ in $(seq 90); do grep -aq "Kernel command line" /vm/log && break; kill -0 $p 2>/dev/null || break; sleep 1; done
kill $p 2>/dev/null; wait $p 2>/dev/null
grep -a -m1 "Kernel command line" /vm/log | tr -d '\r' | grep . || { cat /vm/err; tail -c 2000 /vm/log; exit 1; }
EOF
docker volume create "$name" >/dev/null
docker run -d --name "$name" --platform linux/amd64 --privileged -v "$name:/vm" debian:trixie-20250811 sleep 1800 >/dev/null
docker run -d --name "$name-vm" -v "$name:/vm" debian:13 sleep 1800 >/dev/null
for f in kernel.test disk.sh make.sh; do docker cp -q "$bin/$f" "$name:/$f"; done
docker cp -q "$bin/start.sh" "$name-vm:/start.sh"
docker exec "$name-vm" sh -c 'apt-get update -qq >/dev/null && apt-get install -y -qq --no-install-recommends qemu-system-x86 ovmf >/dev/null 2>&1' & vm=$!
docker exec "$name" bash /make.sh
wait $vm
start() { line="$(docker exec "$name-vm" bash /start.sh)" || { echo "$1: no start: $line"; exit 1; }; echo "$1: $line"; }
fail() { echo "FAIL: $1"; exit 1; }
start first
[[ "$line" == *" system.flag=1 tried.flag=1 panic=20 cortex.trial="* ]] || fail "the trial did not start"
start second
[[ "$line" == *" system.flag=1"* && "$line" != *tried* && "$line" != *cortex* ]] || fail "the trial came back"
docker exec "$name" bash -ec '. /disk.sh; up; step keep; down'
start third
[[ "$line" == *" system.flag=1 kept.flag=1"* && "$line" != *cortex* ]] || fail "the kept flag is not there"
start fourth
[[ "$line" == *" system.flag=1 kept.flag=1"* ]] || fail "the kept flag went away"
echo "PASS: tried once, kept for good"
