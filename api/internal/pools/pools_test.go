package pools

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"

	"cortex/api/internal/types"
	"cortex/api/lib/lsblk"
)

// world is a fake NAS: disks by kernel name, what lsblk sees on each, the btrfs
// pools, and a log of every command a run executed.
type world struct {
	disks  []types.DiskEntry
	nodes  map[string]lsblk.Node
	pools  []types.Filesystem
	ran    []string
	failOn string
	fstab  []string
	// found is what `find <mount point> -printf` prints per mount point; a
	// value starting with "ERR:" fails with the rest as output.
	found     map[string]string
	keepPools bool // wipe "succeeds" but the pool stays visible
}

func disk(id, name string) types.DiskEntry {
	return types.DiskEntry{ID: id, Alias: "Disk " + id, Present: true, Device: "/dev/" + name, SizeBytes: 6e12}
}

func blank(name string) lsblk.Node { return lsblk.Node{Name: name, Path: "/dev/" + name, Type: "disk"} }

func withPart(name, fstype, label string, mounts ...string) lsblk.Node {
	n := blank(name)
	n.Children = []lsblk.Node{{Name: name + "1", Path: "/dev/" + name + "1", Type: "part", FSType: fstype, Label: label, Mounts: mounts}}
	return n
}

// newWorld: sda/sdb/sdc/sdd blank, sde holds an unmounted btrfs pool member,
// sdf holds a mounted pool, nvme0n1 is the system disk, sdg is a clean raid5
// pool member set mounted at /mnt/tank.
func newWorld() *world {
	w := &world{
		disks: []types.DiskEntry{disk("a", "sda"), disk("b", "sdb"), disk("c", "sdc"), disk("d", "sdd"),
			disk("e", "sde"), disk("f", "sdf"), disk("sys", "nvme0n1")},
		nodes: map[string]lsblk.Node{
			"sda": blank("sda"), "sdb": blank("sdb"), "sdc": blank("sdc"), "sdd": blank("sdd"),
			"sde":     withPart("sde", "btrfs", "old-data"),
			"sdf":     withPart("sdf", "btrfs", "media", "/mnt/media"),
			"nvme0n1": withPart("nvme0n1", "ext4", "root", "/"),
		},
		pools: []types.Filesystem{
			{UUID: "old-uuid", Label: "old-data", Devices: []string{"/dev/sde1"}},
			{UUID: "tank-uuid", Label: "tank", Mount: "/mnt/tank", RaidProfile: "RAID5", Devices: []string{"/dev/sdx", "/dev/sdy", "/dev/sdz"}},
			{UUID: "six-uuid", Label: "six", Mount: "/mnt/six", RaidProfile: "RAID6", Devices: []string{"/dev/sdp", "/dev/sdq", "/dev/sdr", "/dev/sds"}},
			{UUID: "off-uuid", Label: "off", RaidProfile: "", Devices: []string{"/dev/sdo"}},
		},
	}
	return w
}

func (w *world) svc() *Service {
	return New(Deps{
		Disks: func() types.DisksData { return types.DisksData{Disks: w.disks} },
		Pools: func(context.Context) ([]types.Filesystem, error) { return w.pools, nil },
		Probe: func(_ context.Context, names ...string) ([]lsblk.Node, error) {
			var out []lsblk.Node
			if len(names) == 0 { // every disk, like lsblk.Tree
				for n := range w.nodes {
					names = append(names, n)
				}
				sort.Strings(names)
			}
			for _, n := range names {
				out = append(out, w.nodes[n])
			}
			return out, nil
		},
		Run: func(_ context.Context, argv []string) (string, error) {
			cmd := strings.Join(argv, " ")
			w.ran = append(w.ran, cmd)
			if w.failOn != "" && strings.HasPrefix(cmd, w.failOn) {
				return "ERROR: device busy", errors.New("exit 1")
			}
			if argv[0] == "find" && len(argv) > 2 && argv[len(argv)-2] == "-printf" {
				out := w.found[argv[1]]
				if rest, bad := strings.CutPrefix(out, "ERR:"); bad {
					return rest, errors.New("exit 1")
				}
				return out, nil
			}
			if argv[0] == "blkid" {
				return "new-uuid\n", nil
			}
			if argv[0] == "wipefs" && !w.keepPools {
				wiped := map[string]bool{}
				for _, p := range argv[2:] {
					wiped[p] = true
				}
				var keep []types.Filesystem
				for _, fs := range w.pools {
					gone := true
					for _, d := range fs.Devices {
						gone = gone && wiped[d]
					}
					if !gone {
						keep = append(keep, fs)
					}
				}
				w.pools = keep
			}
			return "", nil
		},
		AddFS: func(uuid, mount, fstype string) error {
			w.fstab = append(w.fstab, "+"+uuid+" "+mount+" "+fstype)
			return nil
		},
		FstabAt: func(mount string) string {
			if mount == "/mnt/backup" {
				return "UUID=old-backup"
			}
			return ""
		},
		DelFS: func(uuid string) error { w.fstab = append(w.fstab, "-"+uuid); return nil },
	})
}

func argvs(r types.PoolResult) []string {
	var out []string
	for _, s := range r.Steps {
		if len(s.Argv) > 0 {
			out = append(out, strings.Join(s.Argv, " "))
		}
	}
	return out
}

func TestCandidates(t *testing.T) {
	w := newWorld()
	got, err := w.svc().Candidates(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]types.PoolCandidate{}
	for _, c := range got.Candidates {
		by[c.DiskID] = c
	}
	cases := []struct {
		id       string
		eligible bool
		reason   string
		existing string
	}{
		{"a", true, "", ""},
		{"e", true, "", "/dev/sde1: btrfs 'old-data' (pool old-data, not mounted)"},
		{"f", false, "/dev/sdf1 is mounted at /mnt/media", ""},
		{"sys", false, "holds the system", ""},
	}
	for _, tc := range cases {
		c := by[tc.id]
		if c.Eligible != tc.eligible || c.Reason != tc.reason || strings.Join(c.Existing, ";") != tc.existing {
			t.Errorf("%s: got %+v", tc.id, c)
		}
	}
}

func TestCreateGuards(t *testing.T) {
	cases := []struct {
		name string
		req  types.CreatePoolRequest
		want error
		msg  string
	}{
		{"bad name", types.CreatePoolRequest{Label: "no spaces", Profile: "raid5", DiskIDs: []string{"a", "b", "c"}, DryRun: true}, ErrInvalid, "name"},
		{"bad profile", types.CreatePoolRequest{Label: "p", Profile: "raid0", DiskIDs: []string{"a", "b", "c"}, DryRun: true}, ErrInvalid, "profile"},
		{"single btrfs takes exactly 1", types.CreatePoolRequest{Label: "p", Profile: "single", DiskIDs: []string{"a", "b"}, DryRun: true}, ErrInvalid, "exactly 1 disk"},
		{"ext4 takes exactly 1", types.CreatePoolRequest{Label: "p", Profile: "ext4", DiskIDs: []string{"a", "b"}, DryRun: true}, ErrInvalid, "exactly 1 disk"},
		{"xfs needs a disk", types.CreatePoolRequest{Label: "p", Profile: "xfs", DryRun: true}, ErrInvalid, "exactly 1 disk"},
		{"raid1 needs 2", types.CreatePoolRequest{Label: "p", Profile: "raid1", DiskIDs: []string{"a"}, DryRun: true}, ErrInvalid, "at least 2"},
		{"xfs label max 12", types.CreatePoolRequest{Label: "thirteen-char", Profile: "xfs", DiskIDs: []string{"a"}, DryRun: true}, ErrInvalid, "at most 12"},
		{"ext4 label max 16", types.CreatePoolRequest{Label: "seventeen-chars-x", Profile: "ext4", DiskIDs: []string{"a"}, DryRun: true}, ErrInvalid, "at most 16"},
		{"mount point used by a live mount", types.CreatePoolRequest{Label: "media", Profile: "ext4", DiskIDs: []string{"a"}, DryRun: true}, ErrConflict, "in use by /dev/sdf1"},
		{"mount point already in fstab", types.CreatePoolRequest{Label: "backup", Profile: "ext4", DiskIDs: []string{"a"}, DryRun: true}, ErrConflict, "already mounts UUID=old-backup"},
		{"deep wipe still needs erase consent for data", types.CreatePoolRequest{Label: "p", Profile: "single", DiskIDs: []string{"e"}, ResetPartitionTable: true, DryRun: true}, ErrInvalid, "confirm erasing"},
		{"single disk holding data needs wipe", types.CreatePoolRequest{Label: "p", Profile: "single", DiskIDs: []string{"e"}, DryRun: true}, ErrInvalid, "confirm erasing"},
		{"raid5 needs 3", types.CreatePoolRequest{Label: "p", Profile: "raid5", DiskIDs: []string{"a", "b"}, DryRun: true}, ErrInvalid, "at least 3"},
		{"raid6 needs 4", types.CreatePoolRequest{Label: "p", Profile: "raid6", DiskIDs: []string{"a", "b", "c"}, DryRun: true}, ErrInvalid, "at least 4"},
		{"name taken", types.CreatePoolRequest{Label: "tank", Profile: "raid5", DiskIDs: []string{"a", "b", "c"}, DryRun: true}, ErrConflict, "already exists"},
		{"duplicate disk", types.CreatePoolRequest{Label: "p", Profile: "raid5", DiskIDs: []string{"a", "a", "b"}, DryRun: true}, ErrInvalid, "twice"},
		{"mounted disk refused even with wipe", types.CreatePoolRequest{Label: "p", Profile: "raid5", DiskIDs: []string{"a", "b", "f"}, EraseExistingData: true, DryRun: true}, ErrInvalid, "mounted at /mnt/media"},
		{"system disk refused", types.CreatePoolRequest{Label: "p", Profile: "raid5", DiskIDs: []string{"a", "b", "sys"}, EraseExistingData: true, DryRun: true}, ErrInvalid, "system"},
		{"data needs wipe", types.CreatePoolRequest{Label: "p", Profile: "raid5", DiskIDs: []string{"a", "b", "e"}, DryRun: true}, ErrInvalid, "confirm erasing"},
		{"real run needs confirm", types.CreatePoolRequest{Label: "p", Profile: "raid5", DiskIDs: []string{"a", "b", "c"}, Confirm: "P"}, ErrInvalid, "confirm"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			_, err := w.svc().Create(context.Background(), tc.req)
			if !errors.Is(err, tc.want) || !strings.Contains(err.Error(), tc.msg) {
				t.Fatalf("err = %v", err)
			}
			if len(w.ran) != 0 {
				t.Fatalf("a refused request ran commands: %v", w.ran)
			}
		})
	}
}

func TestCreatePlans(t *testing.T) {
	cases := []struct {
		name string
		req  types.CreatePoolRequest
		want []string
	}{
		{"raid5 on blank disks", types.CreatePoolRequest{Label: "tank2", Profile: "raid5", DiskIDs: []string{"a", "b", "c"}, DryRun: true}, []string{
			"mkfs.btrfs -L tank2 -d raid5 -m raid1 /dev/sda /dev/sdb /dev/sdc",
			"mkdir -p /mnt/tank2", "mount -t btrfs /dev/sda /mnt/tank2", "blkid -s UUID -o value /dev/sda"}},
		{"raid6 wipes the old member first", types.CreatePoolRequest{Label: "big", Profile: "raid6", DiskIDs: []string{"a", "b", "c", "e"}, EraseExistingData: true, DryRun: true}, []string{
			"wipefs -a /dev/sde1 /dev/sde",
			"mkfs.btrfs -L big -d raid6 -m raid1c3 /dev/sda /dev/sdb /dev/sdc /dev/sde",
			"mkdir -p /mnt/big", "mount -t btrfs /dev/sda /mnt/big", "blkid -s UUID -o value /dev/sda"}},
		{"raid1 mirror", types.CreatePoolRequest{Label: "mirror", Profile: "raid1", DiskIDs: []string{"a", "b"}, DryRun: true}, []string{
			"mkfs.btrfs -L mirror -d raid1 -m raid1 /dev/sda /dev/sdb",
			"mkdir -p /mnt/mirror", "mount -t btrfs /dev/sda /mnt/mirror", "blkid -s UUID -o value /dev/sda"}},
		{"single-disk btrfs wipes then formats", types.CreatePoolRequest{Label: "bk", Profile: "single", DiskIDs: []string{"e"}, EraseExistingData: true, DryRun: true}, []string{
			"wipefs -a /dev/sde1 /dev/sde",
			"mkfs.btrfs -L bk -d single -m single /dev/sde",
			"mkdir -p /mnt/bk", "mount -t btrfs /dev/sde /mnt/bk", "blkid -s UUID -o value /dev/sde"}},
		{"ext4 volume", types.CreatePoolRequest{Label: "scratch", Profile: "ext4", DiskIDs: []string{"d"}, DryRun: true}, []string{
			"mkfs.ext4 -L scratch /dev/sdd",
			"mkdir -p /mnt/scratch", "mount -t ext4 /dev/sdd /mnt/scratch", "blkid -s UUID -o value /dev/sdd"}},
		{"deep wipe resets a blank disk too", types.CreatePoolRequest{Label: "bk", Profile: "ext4", DiskIDs: []string{"d"}, ResetPartitionTable: true, DryRun: true}, []string{
			"wipefs --all --force /dev/sdd", "blockdev --rereadpt /dev/sdd",
			"mkfs.ext4 -L bk /dev/sdd",
			"mkdir -p /mnt/bk", "mount -t ext4 /dev/sdd /mnt/bk", "blkid -s UUID -o value /dev/sdd"}},
		{"deep wipe forces partitions then disk", types.CreatePoolRequest{Label: "bk", Profile: "single", DiskIDs: []string{"e"}, EraseExistingData: true, ResetPartitionTable: true, DryRun: true}, []string{
			"wipefs --all --force /dev/sde1 /dev/sde", "blockdev --rereadpt /dev/sde",
			"mkfs.btrfs -L bk -d single -m single /dev/sde",
			"mkdir -p /mnt/bk", "mount -t btrfs /dev/sde /mnt/bk", "blkid -s UUID -o value /dev/sde"}},
		{"xfs volume", types.CreatePoolRequest{Label: "vids", Profile: "xfs", DiskIDs: []string{"d"}, DryRun: true}, []string{
			"mkfs.xfs -L vids /dev/sdd",
			"mkdir -p /mnt/vids", "mount -t xfs /dev/sdd /mnt/vids", "blkid -s UUID -o value /dev/sdd"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			res, err := w.svc().Create(context.Background(), tc.req)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Join(argvs(res), "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("plan:\n%s", strings.Join(argvs(res), "\n"))
			}
			if len(w.ran) != 0 || len(w.fstab) != 0 {
				t.Fatalf("dry run executed: %v %v", w.ran, w.fstab)
			}
		})
	}
}

func TestCreateRunsAndWritesFstab(t *testing.T) {
	w := newWorld()
	res, err := w.svc().Create(context.Background(), types.CreatePoolRequest{Label: "tank2", Profile: "raid5", DiskIDs: []string{"a", "b", "c"}, Confirm: "tank2"})
	if err != nil || res.Error != "" {
		t.Fatalf("err=%v res=%+v", err, res)
	}
	if len(w.ran) != 4 || w.fstab[0] != "+new-uuid /mnt/tank2 btrfs" {
		t.Fatalf("ran=%v fstab=%v", w.ran, w.fstab)
	}
	for _, s := range res.Steps {
		if !s.Done {
			t.Fatalf("step not done: %+v", s)
		}
	}
}

func TestRunStopsAtFirstFailure(t *testing.T) {
	w := newWorld()
	w.failOn = "mkfs.btrfs"
	res, err := w.svc().Create(context.Background(), types.CreatePoolRequest{Label: "tank2", Profile: "raid5", DiskIDs: []string{"a", "b", "c"}, Confirm: "tank2"})
	if err != nil {
		t.Fatal(err)
	}
	if len(w.ran) != 1 || res.Error == "" || res.Steps[0].Output != "ERROR: device busy" || len(w.fstab) != 0 {
		t.Fatalf("ran=%v res=%+v", w.ran, res)
	}
}

func TestAddDevice(t *testing.T) {
	cases := []struct {
		name  string
		uuid  string
		req   types.AddPoolDeviceRequest
		setup func(*world)
		err   error
		msg   string
		plan  []string
	}{
		{name: "extend raid5", uuid: "tank-uuid", req: types.AddPoolDeviceRequest{DiskID: "a", Mode: "extend", DryRun: true},
			plan: []string{"btrfs device add /dev/sda /mnt/tank", "btrfs balance start --bg --full-balance /mnt/tank"}},
		{name: "convert raid5 to raid6", uuid: "tank-uuid", req: types.AddPoolDeviceRequest{DiskID: "a", Mode: "convert", DryRun: true},
			plan: []string{"btrfs device add /dev/sda /mnt/tank", "btrfs balance start --bg -dconvert=raid6 -mconvert=raid1c3 /mnt/tank"}},
		{name: "extend raid6", uuid: "six-uuid", req: types.AddPoolDeviceRequest{DiskID: "a", Mode: "extend", DryRun: true},
			plan: []string{"btrfs device add /dev/sda /mnt/six", "btrfs balance start --bg --full-balance /mnt/six"}},
		{name: "extend raid1", uuid: "tank-uuid", req: types.AddPoolDeviceRequest{DiskID: "a", Mode: "extend", DryRun: true},
			setup: func(w *world) { w.pools[1].RaidProfile = "RAID1" },
			plan:  []string{"btrfs device add /dev/sda /mnt/tank", "btrfs balance start --bg --full-balance /mnt/tank"}},
		{name: "raid1 cannot convert", uuid: "tank-uuid", req: types.AddPoolDeviceRequest{DiskID: "a", Mode: "convert", DryRun: true},
			setup: func(w *world) { w.pools[1].RaidProfile = "RAID1" }, err: ErrInvalid, msg: "already RAID1"},
		{name: "raid6 cannot convert", uuid: "six-uuid", req: types.AddPoolDeviceRequest{DiskID: "a", Mode: "convert", DryRun: true}, err: ErrInvalid, msg: "already RAID6"},
		{name: "unmounted pool", uuid: "off-uuid", req: types.AddPoolDeviceRequest{DiskID: "a", Mode: "extend", DryRun: true}, err: ErrConflict, msg: "not mounted"},
		{name: "balance running", uuid: "tank-uuid", req: types.AddPoolDeviceRequest{DiskID: "a", Mode: "extend", DryRun: true},
			setup: func(w *world) { w.pools[1].BalanceRunning = true }, err: ErrConflict, msg: "balance"},
		{name: "single pool not managed", uuid: "tank-uuid", req: types.AddPoolDeviceRequest{DiskID: "a", Mode: "extend", DryRun: true},
			setup: func(w *world) { w.pools[1].RaidProfile = "single" }, err: ErrInvalid, msg: "only RAID 1, RAID 5 and RAID 6"},
		{name: "bad mode", uuid: "tank-uuid", req: types.AddPoolDeviceRequest{DiskID: "a", Mode: "remove", DryRun: true}, err: ErrInvalid, msg: "mode"},
		{name: "unknown pool", uuid: "nope", req: types.AddPoolDeviceRequest{DiskID: "a", Mode: "extend", DryRun: true}, err: ErrNotFound, msg: "no pool"},
		{name: "real run needs confirm", uuid: "tank-uuid", req: types.AddPoolDeviceRequest{DiskID: "a", Mode: "extend", Confirm: "nope"}, err: ErrInvalid, msg: "confirm"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			if tc.setup != nil {
				tc.setup(w)
			}
			res, err := w.svc().AddDevice(context.Background(), tc.uuid, tc.req)
			if tc.err != nil {
				if !errors.Is(err, tc.err) || !strings.Contains(err.Error(), tc.msg) {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if strings.Join(argvs(res), "\n") != strings.Join(tc.plan, "\n") {
				t.Fatalf("plan:\n%s", strings.Join(argvs(res), "\n"))
			}
			if tc.req.Mode == "convert" && !strings.Contains(strings.Join(res.Warnings, " "), "backup") {
				t.Fatalf("convert warnings missing: %v", res.Warnings)
			}
			if len(w.ran) != 0 {
				t.Fatalf("dry run executed %v", w.ran)
			}
		})
	}
}

func TestDelete(t *testing.T) {
	w := newWorld()
	res, err := w.svc().Delete(context.Background(), "tank-uuid", types.DeletePoolRequest{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(argvs(res), "\n"); got != "umount /mnt/tank\nwipefs -a /dev/sdx /dev/sdy /dev/sdz\nbtrfs device scan --forget" {
		t.Fatalf("plan:\n%s", got)
	}
	if _, err := w.svc().Delete(context.Background(), "tank-uuid", types.DeletePoolRequest{Confirm: "TANK"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("confirm mismatch err = %v", err)
	}
	res, err = w.svc().Delete(context.Background(), "tank-uuid", types.DeletePoolRequest{Confirm: "tank"})
	if err != nil || res.Error != "" || len(w.ran) != 3 || w.fstab[0] != "-tank-uuid" {
		t.Fatalf("err=%v res=%+v ran=%v fstab=%v", err, res, w.ran, w.fstab)
	}
}

// The NAS case: sdc and sdd are clones carrying the same btrfs UUID, and
// btrfs show lists only sdc1. Delete must erase both, and must not report
// success while the pool is still visible.
func TestDeleteErasesClonedCopies(t *testing.T) {
	w := newWorld()
	clone := withPart("sdd", "btrfs", "")
	clone.Children[0].UUID = "old-uuid"
	w.nodes["sdd"] = clone
	w.nodes["sde"].Children[0].UUID = "old-uuid"
	res, err := w.svc().Delete(context.Background(), "old-uuid", types.DeletePoolRequest{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := argvs(res)[0]; got != "wipefs -a /dev/sdd1 /dev/sde1" {
		t.Fatalf("wipe = %q", got)
	}
	if !strings.Contains(strings.Join(res.Warnings, " "), "cloned disks") {
		t.Fatalf("warnings: %v", res.Warnings)
	}
	cands, _ := w.svc().Candidates(context.Background())
	for _, c := range cands.Candidates {
		if c.DiskID == "d" && !strings.Contains(strings.Join(c.Existing, " "), "cloned copy") {
			t.Fatalf("clone not flagged: %+v", c)
		}
	}
}

func TestDeleteReportsPoolStillPresent(t *testing.T) {
	w := newWorld()
	w.keepPools = true
	res, err := w.svc().Delete(context.Background(), "old-uuid", types.DeletePoolRequest{Confirm: "old-data"})
	if err != nil || !strings.Contains(res.Error, "still present") {
		t.Fatalf("err=%v res.Error=%q", err, res.Error)
	}
}

func TestOneOperationAtATime(t *testing.T) {
	w := newWorld()
	s := w.svc()
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.Create(context.Background(), types.CreatePoolRequest{Label: "tank2", Profile: "raid5", DiskIDs: []string{"a", "b", "c"}, Confirm: "tank2"})
	if !errors.Is(err, ErrConflict) || len(w.ran) != 0 {
		t.Fatalf("err=%v ran=%v", err, w.ran)
	}
}

func TestCreateVolumeRunsAndWritesFstab(t *testing.T) {
	cases := []struct {
		name     string
		req      types.CreatePoolRequest
		fstab    string
		warnings []string
	}{
		{"ext4", types.CreatePoolRequest{Label: "scratch", Profile: "ext4", DiskIDs: []string{"d"}, Confirm: "scratch"}, "+new-uuid /mnt/scratch ext4", []string{noRedundancy}},
		{"xfs", types.CreatePoolRequest{Label: "vids", Profile: "xfs", DiskIDs: []string{"d"}, Confirm: "vids"}, "+new-uuid /mnt/vids xfs", []string{noRedundancy}},
		{"single btrfs", types.CreatePoolRequest{Label: "bk", Profile: "single", DiskIDs: []string{"d"}, Confirm: "bk"}, "+new-uuid /mnt/bk btrfs", []string{noRedundancy}},
		{"raid1 has no warning", types.CreatePoolRequest{Label: "mirror", Profile: "raid1", DiskIDs: []string{"a", "b"}, Confirm: "mirror"}, "+new-uuid /mnt/mirror btrfs", []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld()
			res, err := w.svc().Create(context.Background(), tc.req)
			if err != nil || res.Error != "" {
				t.Fatalf("err=%v res=%+v", err, res)
			}
			if len(w.fstab) != 1 || w.fstab[0] != tc.fstab {
				t.Fatalf("fstab=%v", w.fstab)
			}
			if strings.Join(res.Warnings, "|") != strings.Join(tc.warnings, "|") || res.Warnings == nil {
				t.Fatalf("warnings=%#v", res.Warnings)
			}
		})
	}
}
