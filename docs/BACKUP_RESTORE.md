# 백업 · 복원 · 무결성 검사

WithAlbum 서버는 세 개의 콘솔 명령으로 라이브러리(메타데이터 DB + 원본 + 목록용 썸네일)를 지킵니다. 원본에서 다시 만들 수 있는 큰 파일은 백업에 넣지 않습니다.

- **화면 크기 미리보기**(`.system/previews`, M133부터): 사진 한 장에 0.5MB쯤이라 3만 5천 장이면 17~20GB입니다. 복원한 뒤 서버가 시작하면 **최근에 찍은 사진부터 뒤에서 다시 만듭니다**(3만 5천 장이면 몇 시간). 목록의 작은 그림은 백업에 들어 있어 복원 직후부터 보이고, 그사이 누가 크게 연 사진은 그 자리에서 먼저 만듭니다(0.5초쯤). HEIC·동영상은 변환 도구(sips·heif-dec·ffmpeg)가 있는 서버에서만 다시 만들어집니다 — 복원할 컴퓨터에도 같은 도구를 두세요(Docker 이미지에는 들어 있음).
- **동영상 재생용 경량본**(`.system/playback`, M50): 복원한 뒤 시작하면 백그라운드에서 새로 만듭니다(그동안 앱은 원본을 재생).

| 명령 | 하는 일 | 서버 실행 중 |
|---|---|---|
| `withalbum-server verify [-hash] [-json]` | DB `integrity_check`·`foreign_key_check`, 모든 원본의 존재·크기(·`-hash`면 SHA-256) 확인. **아무것도 바꾸지 않음** | 가능 (잠금 안 잡음) |
| `withalbum-server backup -to DIR [-rehash] [-keep N] [-json]` | 일관된 스냅샷(DB `VACUUM INTO` + 원본 증분 복사 + SHA-256 매니페스트), `-keep N`이면 완성 후 오래된 스냅샷 정리 | 가능 (백업 대상의 잠금만) |
| `withalbum-server restore -from SNAPSHOT [-check] [-replace] [-json]` | 스냅샷 검증 후 저장소에 원자적으로 활성화 | **불가** — 서버를 먼저 중지 (`LOCKED`로 거부) |

`restore -check`는 저장소를 건드리지 않고 스냅샷만 전수 검증하므로 서버 실행 중에도 됩니다.

> **백업은 민감정보입니다.** 스냅샷 DB에는 계정의 비밀번호 해시(Argon2id), 세션 토큰 해시, 감사 로그, 앨범·파일 이름이 들어 있고, `pool/`에는 모든 원본 사진이 있습니다. 백업 디스크를 라이브러리 디스크만큼 보호하세요. 파일은 0600(원본 0400), 디렉터리는 0700으로 만들어지며 `backup -init`은 대상 디렉터리를 0700으로 바꿉니다. 클라우드 동기화 폴더나 공유 폴더를 백업 대상으로 쓰지 마세요.

> **같은 디스크의 백업은 백업이 아닙니다.** 대상이 저장소와 같은 파일시스템이면 `backup`이 경고를 출력합니다. 디스크 고장·분실에 대비하려면 별도 외장 디스크를 쓰세요.

## 처음 한 번: 백업 디스크 등록

```bash
# 백업 디스크에 빈 디렉터리를 직접 만든다 (WithAlbum은 대상을 자동 생성하지 않음)
mkdir /Volumes/BackupDisk/WithAlbumBackup
WITHALBUM_ROOT=/Volumes/ExternalSSD/WithAlbum ./withalbum-server backup -init -to /Volumes/BackupDisk/WithAlbumBackup
```

`-init`은 마커 `.withalbum-backup-target.json`(랜덤 target_id)을 기록합니다. 저장소 마커(`.withalbum-volume.json`)와 다른 파일이라 백업 디스크를 서버 저장소로 잘못 열 수 없고, 그 반대도 거부됩니다. 이후 모든 백업은 대상의 마커와 장치 번호를 **쓰기 직전마다** 재확인하므로, 백업 디스크가 빠져서 같은 경로가 내장 디스크에 생겨도 거기에 쓰지 않습니다(저장소 볼륨 가드와 같은 원리).

## 백업

```bash
WITHALBUM_ROOT=/Volumes/ExternalSSD/WithAlbum ./withalbum-server backup -to /Volumes/BackupDisk/WithAlbumBackup
```

- 서버를 멈출 필요가 없습니다. 업로드 중에도 스냅샷은 일관됩니다:
  1. DB는 SQLite `VACUUM INTO`로 한 읽기 트랜잭션 시점의 완전한 사본을 만듭니다(WAL 내용 포함, 업로드를 막지 않음).
  2. 그 스냅샷이 가리키는 원본만 복사합니다. 업로드는 원본 파일을 pool에 쓰고 fsync한 **뒤에** DB 행을 커밋하므로, 스냅샷에 있는 원본은 반드시 이미 존재합니다. pool 파일은 한번 쓰면 바뀌지 않습니다.
  3. 원본은 복사하면서 해시를 계산해 이름(SHA-256)과 비교합니다. 원본이 손상돼 있으면 좋은 백업 사본을 덮어쓰지 않고 백업을 실패로 끝냅니다.
- **증분:** 원본·썸네일은 대상의 `pool/`·`thumbs/`를 모든 스냅샷이 공유하므로 새 파일만 복사됩니다. 이미 있는 원본은 크기로, 썸네일은 지난 스냅샷에 적힌 크기·시각으로 확인하고 다시 읽지 않습니다. 대상에 원본만 들어갈 자리가 있으면 썸네일 없이 백업을 끝냅니다(썸네일도 다시 만들 수 있음). `-rehash`를 주면 대상 사본도 다시 해시해, 손상된 사본은 `damaged/`로 옮기고(삭제 안 함) 원본에서 다시 복사합니다.
- 스냅샷은 `snapshots/.partial-<id>/`에 만들어지고, DB·원본·매니페스트가 모두 fsync된 뒤에야 `snapshots/<id>/`로 rename됩니다. 중간에 끊기면 다음 백업이 `.partial-*`과 `tmp/`를 지우고(복사본일 뿐) 새로 만듭니다. 완성된 이전 스냅샷과 pool 파일은 그대로입니다.
- 종료 코드: `0` 완료, `1` 실패 또는 "스냅샷은 완성됐지만 라이브러리 자체에 사라지거나 크기가 다른 원본이 있음"(대상에 이미 좋은 사본이 있던 경우 — `verify`로 확인 후 복구), `2` 잘못된 인자.

### 백업 대상 구조

```text
WithAlbumBackup/
├── .withalbum-backup-target.json   # 백업 대상 마커
├── withalbum.lock                  # 백업 중 잠금 (동시에 두 백업 금지)
├── pool/<sha[:2]>/<sha>            # 원본 (모든 스냅샷 공유, 0400)
├── thumbs/<sha[:2]>/<sha>.jpg      # 목록용 썸네일 (모든 스냅샷 공유)
├── previews/<sha[:2]>/<sha>.jpg    # v0.1.0-alpha.39까지 만든 스냅샷의 미리보기 (그 스냅샷이 모두 사라지면 함께 지워짐)
├── snapshots/<UTC>-<rand>/
│   ├── withalbum.db                # DB 스냅샷 (0600)
│   └── manifest.json               # 형식(2, M133부터), 생성 시각, 원본 volume_id·library_id, 스키마 버전, DB 크기·SHA-256, 원본 목록(sha256·bytes), 썸네일 목록(크기·파일 SHA-256·시각)
├── tmp/                            # 복사 중 임시 파일
└── damaged/                        # -rehash가 찾은 손상 사본 (자동 삭제 안 함)
```

### 보존 개수 (`-keep N`)

`backup -to DIR -keep N`은 새 스냅샷이 **완성된 뒤에만** 가장 오래된 완성 스냅샷부터 지워 N개(새 것 포함)를 남깁니다. 백업이 실패하면 아무것도 지우지 않습니다. 지울 스냅샷은 먼저 `snapshots/.partial-pruned-<id>`로 rename(원자적)한 뒤 삭제하므로, 중간에 끊겨도 반쯤 지워진 스냅샷이 정상 이름으로 남지 않고 다음 백업이 정리합니다. 스냅샷 이름 형식(`<UTC>-<6hex>`)이고 `manifest.json`이 있는 디렉터리만 셉니다(다른 디렉터리는 건드리지 않음). 정리가 실패하면 새 스냅샷은 완성된 상태로 남고 경고와 종료 코드 1을 냅니다(JSON `prune_error`). 직접 지울 때도 `snapshots/<id>`만 지우세요 — `pool/`은 다음 백업이 정리합니다.

**다른 라이브러리의 스냅샷은 세지도 지우지도 않습니다.** 서버를 새로 만들어 예전 서버가 쓰던 백업 디스크에 이어서 백업해도, 예전 서버의 스냅샷과 사진은 그대로 남습니다(그것이 유일한 사본일 수 있으므로). 라이브러리는 DB에 처음 한 번 만들어지는 무작위 값(`library_id`)으로 구별하며, 복원으로 디스크를 옮겨도 같습니다. 필요 없어진 예전 스냅샷은 `snapshots/<id>`를 직접 지우세요.

### 완전히 지운 사진 (M133)

휴지통에서도 사라진 사진의 원본은 **그 사진이 들어 있는 마지막 스냅샷이 정리될 때 백업에서도 지워집니다.** 매일 백업하고 14개를 남기면 완전히 지운 날부터 약 14일 뒤입니다. 그 뒤에는 백업에서도 되살릴 수 없습니다. `-keep` 없이(관리 화면에서는 "모두 남김") 쓰면 스냅샷이 사라지지 않으므로 지운 사진도 계속 남습니다.

- 새 스냅샷이 완성된 뒤에, 남아 있는 **모든** 스냅샷의 매니페스트를 읽어 어디에도 없는 파일만 `pool/`·`thumbs/`·`previews/`·`damaged/`에서 지웁니다. 이름을 바꿔 둔 스냅샷 디렉터리도 그 안의 사진을 지킵니다.
- 읽을 수 없는 스냅샷이 하나라도 있으면 아무것도 지우지 않고 까닭을 알립니다(JSON `tidy_skipped`, 관리 화면 "주의"). 백업 자체는 성공입니다.
- 백업이 실패하면 아무것도 지우지 않습니다. 백업이 만들지 않은 이름의 파일은 건드리지 않습니다.
- 지운 개수와 크기는 보고서(`removed_originals`, `removed_original_bytes`)와 관리 화면에 나옵니다.

## 무결성 검사 (verify)

```bash
WITHALBUM_ROOT=/Volumes/ExternalSSD/WithAlbum ./withalbum-server verify          # 빠름: 존재·크기
WITHALBUM_ROOT=/Volumes/ExternalSSD/WithAlbum ./withalbum-server verify -hash    # 전수: 모든 원본 SHA-256
```

- 기동 재조정은 크기만 비교하므로 **같은 크기로 내용이 바뀐 손상**(배드 섹터, 비트 반전)은 `verify -hash`로만 찾습니다. 좋은 사본이 백업에 남아 있을 때 찾아야 하므로 정기적으로 실행하세요.
- 문제마다 원본 경로와 그 원본을 쓰는 자산(`asset_id`, 파일명, `folder_id`)을 보고합니다. 손상된 원본은 건드리지 않습니다.
- 경고(실패 아님): 준비 표시된 프리뷰 누락, DB 행 없는 pool 파일(진행 중 업로드이거나 다음 기동 때 `orphans/`로 격리), `.system/incoming` 파일 수, `.system/orphans` 파일 수·용량.
- 종료 코드: `0` 정상, `1` 문제 발견, `3` 검사 자체 실패(저장소·DB 열기 불가 등).
- DB를 짧은 쿼리로 나눠 읽어 서버의 WAL 체크포인트를 오래 막지 않습니다. `-hash`는 라이브러리 전체를 읽으므로 디스크 부하가 큽니다(속도 제한 옵션은 아직 없음).

### 손상·누락 원본 복구

1. `verify -hash`가 알려준 sha256의 사본이 백업에 있는지: `ls <백업>/pool/<sha 앞 2자>/<sha>` 후 `shasum -a 256`으로 이름과 같은지 확인.
2. 서버를 중지하고, 손상된 파일을 지우지 말고 다른 곳으로 옮긴 뒤 백업 사본을 `.system/pool/<sha 앞 2자>/<sha>`에 복사(`chmod 0400`).
3. `verify -hash`로 확인. 또는 같은 파일을 앱에서 다시 업로드해도 복구됩니다(같은 SHA-256).
4. 라이브러리 전체가 의심스러우면 아래 "복원"을 하세요.

### orphans/ 보존 정책

`.system/orphans/`에는 기동 재조정이 격리한 "DB에 없는 원본"(업로드가 커밋 직전에 끊긴 파일)과 교체된 손상 파일이 `<sha256>.<사유>.<UTC>` 이름으로 들어갑니다. **서버는 이 디렉터리를 절대 자동 삭제하지 않습니다.** 클라이언트는 성공 응답을 받지 못했으므로 다시 업로드하는 것이 정상이고, 그러면 같은 원본이 pool에 다시 들어옵니다. `verify`가 파일 수·용량을 보고하니, 최근 백업이 완료되고 `verify`가 정상인 상태에서 운영자가 판단해 지우세요.

## 복원

```bash
# 0) 서버 중지 (restore는 저장소 잠금을 잡으며 서버 실행 중이면 LOCKED로 거부)
# 1) 스냅샷만 검증 (아무것도 쓰지 않음, 모든 원본 해시)
./withalbum-server restore -from /Volumes/BackupDisk/WithAlbumBackup/snapshots/<id> -check
# 2) 새 디스크에 저장소 초기화 후 복원
mkdir /Volumes/NewSSD/WithAlbum
WITHALBUM_ROOT=/Volumes/NewSSD/WithAlbum ./withalbum-server -init-storage
WITHALBUM_ROOT=/Volumes/NewSSD/WithAlbum ./withalbum-server restore -from /Volumes/BackupDisk/WithAlbumBackup/snapshots/<id>
# 3) 서버 기동, verify
```

- 기본은 **비어 있는 초기화된 저장소에만** 복원합니다(`.system`에 잠금 파일 외 내용이 있으면 거부). 기존 라이브러리 위에 복원하려면 `-replace`: 기존 `.system`은 `.system.before-restore-<UTC>`로 이름만 바뀌어 **보존**되며 삭제되지 않습니다. 복원 결과를 확인한 뒤 직접 지우세요.
- 절차:
  1. 매니페스트 형식 검사, 스냅샷 DB의 SHA-256이 매니페스트와 같은지, `integrity_check`·`foreign_key_check`, 스키마 버전이 이 바이너리보다 높지 않은지, DB의 blobs 목록이 매니페스트와 정확히 같은지 확인.
  2. `<root>/.system-restore`(스테이징)에 DB·원본(0400)·썸네일(예전 스냅샷은 미리보기)을 복사하며 하나하나 해시 검증. 실패하면 아무것도 활성화하지 않음. 미리보기를 다시 만들라는 표시(`previews-rebuild`)를 남김.
  3. 스테이징 DB를 이 바이너리 스키마로 마이그레이션하고, **모든 세션과 기기를 폐기**(`revoke_reason=restore`)하고 진행 중이던 재개 업로드 세션(부분 파일은 백업 대상이 아님)을 지우고 감사 로그 `storage.restore`를 같은 트랜잭션에 기록, WAL 체크포인트. 앱은 같은 `Idempotency-Key`로 새 업로드 세션을 만들어 다시 보냅니다.
  4. 저널 `<root>/.withalbum-restore.json` 기록 → 기존 `.system`을 보존 이름으로 rename → 스테이징을 `.system`으로 rename → 저널 삭제. 각 단계 fsync.
- **세션 폐기 이유:** 백업 시점 이후에 해지한 기기(분실한 휴대폰 등)의 세션이 복원으로 되살아나면 안 되기 때문입니다. 복원 후 모든 기기와 웹은 다시 로그인해야 합니다. 비밀번호는 백업 시점의 값으로 돌아갑니다(그 뒤에 바꾼 비밀번호는 무효) — 필요하면 `admin reset-password`.
- 백업에는 TLS 키(`.system/tls/server.pem`)가 들어가지 않습니다. 복원 후 `-tls`로 기동하면 새 키가 만들어져 모든 기기를 다시 페어링해야 합니다. 같은 키를 유지하려면 기동 전에 `.system.before-restore-<UTC>/tls/server.pem`을 `.system/tls/`로(0600 유지) 옮기세요.
- 백업 이후에 올라온 사진은 복원된 라이브러리에 없습니다. `-replace`로 덮었다면 `.system.before-restore-<UTC>/pool`에 남아 있습니다.
- 복원 후 저장소 루트에 `.withalbum-restore.lock`(복원 명령끼리의 잠금)이 남습니다. 지워도 됩니다.

### 중단된 복원

- 저널을 쓰기 전에 끊기면: 기존 `.system`은 그대로이고 서버도 정상 기동합니다. `.system-restore`는 다음 복원이 지우고 새로 만듭니다.
- 저널을 쓴 뒤에 끊기면: 서버·`admin`·`migrate-legacy`·`verify`·`backup`이 모두 "복원이 중단됨"으로 기동을 거부합니다(반쯤 바뀐 저장소에서 새 DB를 만들지 않도록). **같은 `restore` 명령을 다시 실행**하면 복사 없이 rename만 이어서 끝냅니다.

## 서버 실행 중 가능한 작업 / 중지가 필요한 작업

| 작업 | 잠금 | 서버 실행 중 |
|---|---|---|
| 서버 | `.system/withalbum.lock` (배타) | — |
| `verify`, `verify -hash` | 없음 (읽기 전용) | 가능 |
| `backup` | 백업 대상의 `withalbum.lock` | 가능 |
| `restore -check` | 없음 | 가능 |
| `restore` | `.system/withalbum.lock` + 루트 `.withalbum-restore.lock` | **불가** |
| `admin ...`, `migrate-legacy -apply` | `.system/withalbum.lock` | 불가 |

## 관리 화면에서 백업·검사·복원 (M89, M100)

**백업 디스크 고르기 (M104):** 관리 화면 → 백업·복구 → **백업 디스크**에 이 컴퓨터의 시스템 디스크와 연결된 디스크가 여유 공간과 함께 나옵니다. 사진 보관 디스크와 같은 디스크(같은 APFS 컨테이너 포함)는 "고장 대비가 안 돼요"로 표시됩니다. 디스크를 고르면 서버가 그 디스크 바로 아래 `WithAlbum Backup` 폴더를 만들어(디스크가 지금 연결돼 있는지 만들기 직전에 다시 확인, 이미 있으면 그대로) 백업 폴더로 등록하고 매일 03:00 자동 백업을 켭니다. 직접 경로를 적는 방법은 그대로이며, 그때는 폴더를 미리 만들어야 합니다.

**자동 복원 검사 (M104):** 자동 백업이 켜져 있으면 일주일에 한 번, 가장 최근 백업을 끝까지 검증합니다(모든 원본 SHA-256 재계산, 아무것도 바꾸지 않음 — 백업 목록의 "검증"과 같음). 결과는 "마지막 검증"에 남고, 실패하면 서버 상태 화면의 할 일에 나옵니다.

관리 화면 → **백업·복구**에서 같은 백업을 실행하고 자동 일정을 정합니다. 서버가 실행 중이어야 하고, 결과는 `.system/backup.json`(0600)에 남습니다.

- **백업 폴더 지정은 이 Mac에서만**: 서버 컴퓨터에서 `http://127.0.0.1:…`로 연 관리 화면(주 리스너, 루프백 주소)만 폴더를 정하거나 바꿀 수 있습니다. LAN에서 연 관리 화면은 "지금 백업"과 결과·일정 확인만 되고, 경로와 백업 목록은 보이지 않습니다. 중계·Funnel로는 관리 화면 자체가 열리지 않습니다.
- 폴더는 미리 만들어 둡니다(서버는 만들지 않음 — 디스크가 빠졌을 때 엉뚱한 곳에 쓰지 않도록). 아직 백업 대상이 아니면 화면이 한 번 묻고 `backup -init`과 같이 등록합니다(권한 0700). 저장소 루트와 겹치는 폴더는 거부합니다.
- **지금 백업**: 백그라운드에서 실행, 진행 줄과 결과(원본 수·새로 복사한 양·같은 디스크 경고·라이브러리 손상 경고·정리한 스냅샷 수)를 보여 줍니다. 한 번에 하나만(백업·검증).
- **자동 백업**: 끔 / 매일 / 매주(요일), 시각(이 Mac의 현지 시각), 남길 스냅샷 수(`-keep`, 처음 값 14개). 서버가 1분마다 확인하고, Mac이 잠자고 있었거나 서버가 꺼져 있던 시각은 다음 확인 때 한 번 실행합니다(그 시각 이후 이미 백업했으면 건너뜀). 저장소 디스크가 빠져 있으면 다음 시각에 다시 시도합니다.
- **백업 목록·검증**: 이 Mac에서는 최근 30개 스냅샷과 "검증"(= `restore -from … -check`, 모든 원본 SHA-256 재계산, 아무것도 바꾸지 않음), "복원"을 보여 줍니다.
- **원본 전체 검사(M100)**: 빠른 검사(= `verify`) / 전체 검사(= `verify -hash`)를 백그라운드로, 읽기만 합니다. LAN 관리 화면에서도 됩니다. 문제 목록은 서버 로그에.
- **복원(M100, 이 Mac에서만)**: 스냅샷의 "복원" → 확인 칸에 `복원` → 먼저 그 스냅샷을 끝까지 검증하고(실패하면 아무것도 바꾸지 않음), 통과하면 저장소 루트에 복원 요청(`.withalbum-restore-request.json`)을 쓰고 서버가 스스로 다시 시작합니다(같은 실행 파일·인자·환경으로 exec). 다음 시작이 저장소를 열기 전에 `restore -from … -replace`와 같은 복원을 실행하고 결과를 `.withalbum-restore-result.json`에 남기며, 관리 화면이 그 결과를 보여 줍니다. 요청 파일은 복원 전에 지워 실패해도 반복하지 않습니다. 모든 기기가 다시 로그인해야 하고, 이전 데이터는 `.system.before-restore-<UTC>`로 남습니다.
- **서버 지문·백업 설정 유지(M100)**: 복원(콘솔 포함)은 지금 `.system/tls`(앱이 고정한 TLS 키)와 `.system/backup.json`을 새 `.system`으로 옮깁니다. 예전에는 복원 뒤 새 키가 만들어져 모든 앱을 다시 연결해야 했습니다.
- 서버가 아예 시작되지 않을 때는 콘솔 명령(아래 "복원")을 씁니다.
- 감사 기록: `server.backup_settings`, `server.backup_run`, `server.backup_check`, `server.verify`, `server.restore_request`(복원 자체는 `storage.restore`). 자세한 실패 이유는 서버 로그에 남고, 화면에는 코드(`target_missing`, `backup_damaged` 등)만 갑니다.
- launchd 예약(아래)과 함께 써도 됩니다. 같은 대상에 동시에 쓰면 나중 것이 `target_busy`로 실패하고 아무것도 바꾸지 않습니다.
- API: `GET /api/v1/admin/backup`, `PUT /api/v1/admin/backup/settings`, `POST /api/v1/admin/backup/run`, `POST /api/v1/admin/backup/check`, `POST /api/v1/admin/backup/verify`, `POST /api/v1/admin/backup/restore`(docs/API_v2.yaml).

## 정기 실행 (macOS launchd)

서버를 띄우지 않은 채로도 백업하려면 launchd가 정해진 시각에 `backup` 명령을 실행하게 합니다(서버가 실행 중이면 위의 관리 화면 자동 백업이 더 간단합니다). `scripts/install-backup-macos.sh`가 사용자 LaunchAgent를 만듭니다(plist는 `plutil`로 생성해 경로의 특수문자도 안전).

```bash
# 백업 대상은 한 번 등록해 둔다
./withalbum-server backup -init -to /Volumes/BackupDisk/WithAlbumBackup
# 매일 03:00 백업, 14개 보존, 일요일 04:00 verify -hash
bash scripts/install-backup-macos.sh --keep 14 --at 03:00 --verify-weekly "$PWD/withalbum-server" /Volumes/BackupDisk/WithAlbumBackup
# 내용만 보기(설치 안 함): --print / 지금 한 번 실행: launchctl kickstart gui/$(id -u)/org.withalbum.backup
# 제거: bash scripts/install-backup-macos.sh --uninstall
```

- 라벨 `org.withalbum.backup`(·`org.withalbum.verify`), `StartCalendarInterval`(Mac이 잠자고 있었으면 깨어날 때 한 번 실행), `LowPriorityIO`·`Nice 10`, 로그 `~/Library/Logs/WithAlbum/backup.log`·`backup.err`(디렉터리 0700).
- 라이브러리는 서버와 같은 규칙으로 찾습니다: 스크립트를 실행할 때 `WITHALBUM_ROOT`(·`WITHALBUM_CONFIG`·`WITHALBUM_VOLUME_ID`)가 있으면 그 값을 에이전트에 기록하고, 없으면 설치 화면이 등록한 저장소(설정 파일)를 씁니다.
- 서버 실행 중에도 백업합니다. 백업 디스크가 연결되지 않은 날은 "does not exist"로 실패하고 아무 데도 쓰지 않습니다(`backup.err` 확인). 저장소 디스크가 빠져 있으면 역시 실패합니다.
- 메뉴 막대 앱에는 아직 백업 설정 화면이 없습니다. Linux는 같은 명령(`backup -to DIR -keep N`)을 systemd timer나 cron으로 실행하세요.

## 복원 훈련 (분기마다 권장)

자동 스크립트: `bash scripts/restore-drill.sh [-n KEEP] /path/to/withalbum-server <백업 대상>`. 백업 → `restore -check` → 임시 디렉터리에 새 저장소를 만들어 복원(라이브러리 위에는 절대 복원하지 않음, 라이브러리의 `WITHALBUM_VOLUME_ID`·설정 파일도 쓰지 않음) → 그 루트에서 `verify -hash`(원본 수가 스냅샷과 같아야 함) → 임시 포트로 서버를 띄워 health `storage: ok`·`integrity: ok` → 임시 디렉터리 삭제(`-k`면 보존). 임시 디렉터리(`-t`, 기본 `$TMPDIR`)에는 라이브러리 전체 사본만큼의 공간이 필요합니다. `--demo`는 작은 임시 라이브러리로 절차만 시험합니다. 하나라도 실패하면 종료 코드 1.

수동 절차:

1. `restore -from <최신 스냅샷> -check` → `OK`.
2. 빈 디렉터리에 `-init-storage` 후 `restore` (실제 라이브러리 아님).
3. 그 디렉터리로 서버를 다른 포트(`WITHALBUM_LISTEN=127.0.0.1:18787`)에 기동해 로그인, 앨범·사진 몇 장의 원본을 내려받아 원래 파일과 SHA-256 비교. 기동 로그 `recovery: ... missing=0 size_mismatch=0`.
4. `verify -hash` → `OK`. 훈련용 디렉터리 삭제.

## 알려진 한계

- 실제 외장 디스크 분리·전원 차단 중 백업/복원은 실기기에서 검증하지 않았습니다(테스트는 단계별 장애 주입으로 재현).
- 원격/클라우드 백업, 점진(분할) scrub과 마지막 검사 시각 기록은 없습니다.
- v0.1.0-alpha.40부터 만든 스냅샷(매니페스트 형식 2)은 v0.1.0-alpha.39까지의 서버로 복원할 수 없습니다("unsupported format 2"). 예전 스냅샷은 새 서버로 그대로 복원됩니다.
- 관리 화면 자동 백업은 서버가 실행 중일 때만 돕니다. 서버 없이 예약하려면 launchd/systemd(메뉴 막대 앱 설정 화면 없음). `install-backup-macos.sh`는 이 Mac에서 `--print`·`plutil -lint`까지 확인했고, 실제 launchd 등록 후 정해진 시각 실행은 실기기 점검 항목입니다.
- 백업 대상이 exFAT이면 파일 모드(0600/0400)가 적용되지 않습니다.
