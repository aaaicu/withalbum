# Docker로 실행하기 — 공유기 설정 없이 서버를 집 안 기기와 떼어 놓기

> **상태: 고급 · 실험판.** 일반 사용자의 기본 경로는 Mac입니다([`INSTALL_MACOS.md`](INSTALL_MACOS.md)). 이 구성은
> 컨테이너·볼륨·포트를 직접 다룰 수 있는 사용자를 위한 것입니다. 실제 Mac mini의 Docker Desktop에서 운영 중이지만
> (2026-12), 빈 기기 설치·디스크 분리·업데이트 되돌리기는 사람이 검증하기 전입니다. 아래 "4. 격리 확인"을 꼭 직접 해 보세요.
> 지금은 **릴리스 태그의 소스에서 이미지를 빌드**합니다(버전 고정 컨테이너 이미지는 아직 배포하지 않음).

## 왜 Docker인가

집 밖 접속(Tailscale Funnel)을 켜면 인터넷에서 서버의 로그인 화면에 닿을 수 있습니다. 서버는 인증·권한·속도
제한으로 지키지만, **서버가 뚫렸다고 가정**하면 다음 걱정은 그 컴퓨터에서 같은 집 와이파이의 **홈캠·공유기
관리 화면·다른 컴퓨터로 넘어가는 것**입니다([`HOME_NETWORK_ISOLATION.md`](HOME_NETWORK_ISOLATION.md)).

가장 좋은 방법은 공유기에서 망을 나누는 것이지만, 공유기가 지원하지 않으면 이 구성으로 대신할 수 있습니다:

```
휴대폰 ──(집 와이파이)──▶ 이 컴퓨터:8787 ─┐
Tailscale Funnel ──▶ 이 컴퓨터 127.0.0.1:8788 ─┤
                                            ▼
                           [edge 컨테이너: 바이트만 전달]
                                            │  internal 네트워크 (바깥으로 나가는 길 없음)
                                            ▼
                           [withalbum 컨테이너: 서버]  ──✕──▶ 홈캠·공유기·다른 기기·인터넷
                                            │
                                    /data = 사진 보관 폴더
```

- **withalbum 컨테이너는 Docker의 `internal` 네트워크에만** 붙습니다. Docker는 이 네트워크에 바깥으로 나가는
  길을 만들지 않으므로, 서버 프로그램이 뚫려도 그 안에서 홈캠·공유기·다른 컴퓨터·인터넷으로 연결을 열 수 없습니다.
- 휴대폰 연결은 **edge 컨테이너**(`withalbum-server forward`)가 받아 서버로 넘깁니다. 내용을 읽거나 바꾸지 않고
  바이트만 옮기므로, 앱과 서버 사이의 TLS·지문 고정은 그대로입니다. edge는 정해진 두 주소(서버의 8787·8788)로만
  연결합니다.
- 서버는 일반 사용자(uid 10001)로, 읽기 전용 파일 시스템·모든 권한(capability) 제거·`no-new-privileges`로 돕니다.
  쓸 수 있는 곳은 사진 보관 폴더(`/data`), 백업용으로 정한 외장 디스크 하나(`/backup-disk`, 아래 "백업"), 작은 `/tmp`입니다.

### 이 구성이 막는 것과 못 막는 것

| | |
|---|---|
| ✅ 막음 | 뚫린 **위드앨범 서버**에서 홈캠·공유기 관리 화면·다른 컴퓨터·인터넷으로 가는 연결 |
| ✅ 줄임 | 서버가 뚫렸을 때 이 컴퓨터의 다른 파일·프로그램까지 닿는 범위(컨테이너 안에 갇힘) |
| ❌ 못 막음 | 같은 와이파이의 **다른 기기**(휴대폰·노트북·스마트 가전)가 뚫렸을 때 그 기기 → 홈캠 |
| ❌ 못 막음 | 사진 보관 폴더 자체: 서버가 뚫리면 `/data`의 사진·DB는 읽히거나 지워질 수 있음 → **백업은 따로** |
| ✅ 막음 | 백업 디스크로 정하지 않은 다른 외장 디스크(서버 컨테이너에 연결하지 않음) |
| ❌ 못 막음 | 백업용으로 정한 디스크(`/backup-disk`): 서버가 뚫리면 백업도 지워질 수 있음 → 중요한 사진은 가끔 다른 디스크에도 복사해 빼 두세요 |
| ❌ 못 막음 | Docker나 그 아래 가상 머신·커널의 취약점(드물지만 있음) — Docker·OS 업데이트 유지 |

그래서 Docker와 함께 아래 "5. 공유기를 못 바꿀 때 같이 할 일"도 해 주세요.

### 이 구성에서 꺼지는 기능

서버가 바깥으로 나갈 수 없으므로, **서버가 먼저 바깥에 연결해야 하는 기능**은 쓸 수 없습니다.

- 중계(`WITHALBUM_RELAY`, 종단 간 암호화 중계) — 대신 Tailscale Funnel을 쓰세요(들어오는 연결이라 됨).

Google·Apple 로그인은 **켜져 있습니다**(M62). 서버 대신 `keys` 컨테이너가 Google·Apple의 공개 서명 키를 받습니다:

- `mailer`는 관리자 확인 번호와 임시 비밀번호 메일만 보냅니다([ADMIN_EMAIL.md](ADMIN_EMAIL.md)). 서버와 네트워크가 아니라 `mail` 볼륨만 나눠 씁니다. 관리 화면에서 넣은 메일 계정은 mailer만 마운트하는 `mail-account` 볼륨에 둡니다. 계정이 없으면 아무것도 보내지 않습니다.
- `keys`는 `withalbum-server oidc-keys`만 돌립니다. 정해진 두 주소(`https://www.googleapis.com/oauth2/v3/certs`,
  `https://appleid.apple.com/auth/keys`)에서 6시간마다 키를 받아 검사한 뒤 `oidc-keys` 볼륨에 씁니다. 다른 주소로
  가지 않고(전달(redirect)도 따라가지 않음), 아무 포트도 열지 않습니다.
- 서버는 그 볼륨을 **읽기 전용**으로 `/keys`에 붙여 파일만 읽습니다(`WITHALBUM_OIDC_KEYS_DIR=/keys`). 서버와 `keys`는
  네트워크를 함께 쓰지 않으므로 서버는 여전히 바깥으로 나갈 길이 없습니다.
- 키 파일이 72시간 넘게 갱신되지 않으면 서버는 그 키를 믿지 않고 Google·Apple 로그인에 `503 provider_unavailable`을
  답합니다(비밀번호 로그인은 그대로). `docker compose logs keys`로 받기 상태를 봅니다.
- 서버에는 위드앨범 앱의 **공개** Google 클라이언트 ID가 들어 있습니다(비밀값 아님). 직접 만든 앱 빌드를 쓰면
  `.env`의 `WITHALBUM_GOOGLE_CLIENT_IDS`로 바꾸고, 끄려면 `off`.

## 1. 준비

| 컴퓨터 | 필요한 것 |
|---|---|
| Mac mini (Apple Silicon) | [Docker Desktop](https://www.docker.com/products/docker-desktop/) — 설정 → Resources → File sharing에 사진 디스크(`/Volumes/...`)가 들어 있는지 확인 |
| Linux (NAS·라즈베리파이 64비트·미니 PC) | Docker Engine + Compose 플러그인(`docker compose version`) |

사진 보관 폴더를 만듭니다(외장 디스크라면 연결된 상태에서):

```sh
mkdir -p /Volumes/PhotoDisk/WithAlbum                 # Mac 예시
sudo mkdir -p /mnt/photos/WithAlbum && sudo chown -R 10001:10001 /mnt/photos/WithAlbum   # Linux 예시
```

이 컴퓨터의 집 주소(휴대폰이 접속할 주소)를 확인합니다. 공유기에서 이 주소를 **고정(DHCP 예약)**해 두면 좋습니다.

```sh
ipconfig getifaddr en0      # Mac (유선이면 en0, 와이파이면 en1일 수 있음)
hostname -I                 # Linux
```

## 2. 설정

릴리스 태그의 소스를 받습니다([최신 버전](https://github.com/aaaicu/withalbum/releases/latest) 번호로):

```sh
git clone https://github.com/aaaicu/withalbum.git && cd withalbum
git checkout v<버전>                     # 예: v0.1.0-alpha.17
cp docker.env.example .env
```

`.env`를 열어 고칩니다:

```sh
WITHALBUM_DATA=/Volumes/PhotoDisk/WithAlbum     # 1에서 만든 폴더
WITHALBUM_LAN_URL=https://192.168.0.10:8787     # 이 컴퓨터의 집 주소:포트
```

비밀번호 초기화 메일은 설치 뒤 관리 화면의 **메일 연결**에서 Gmail 주소와 앱 비밀번호를 넣으면 됩니다(`.env` 수정·재시작
필요 없음). 앱 비밀번호는 `mailer` 컨테이너만 보관하고 사진 서버에는 남지 않습니다. `.env`의 `WITHALBUM_SMTP_*`로 해도
됩니다(그때는 `chmod 600 .env`). 자세한 내용은 [ADMIN_EMAIL.md](ADMIN_EMAIL.md).

## 3. 처음 한 번 — 저장소 등록 · 관리자 만들기 · 시작

```sh
docker compose build
docker compose run --rm withalbum -init-storage                  # 폴더를 사진 보관소로 등록 (볼륨 ID가 출력됨)
docker compose run --rm withalbum admin init -login <관리자 이메일>  # 관리자 비밀번호를 물어봄 (10자 이상, 특수문자 포함)
docker compose up -d
docker compose logs -f withalbum                                 # "listening" 줄과 TLS 지문 확인, Ctrl+C로 빠져나옴
```

- 컨테이너에서는 Mac의 **설치 화면(브라우저)을 쓸 수 없습니다.** 위 두 명령이 설치 화면 대신입니다.
- 관리 화면에 처음 로그인하면 **메일 연결** 화면이 열립니다. 메일 주소와 앱 비밀번호를 넣어 연결을 확인하고, 관리자 이메일로 6자리
  번호를 보내 확인까지 마칩니다. 확인해야 "비밀번호를 잊었어요"로 임시 비밀번호를 받을 수 있습니다.
- 관리 화면: 같은 와이파이의 컴퓨터 브라우저에서 `https://192.168.0.10:8787/` (자체 서명 인증서라 경고가
  나옵니다 — 주소창의 지문이 아래 `tls` 명령의 지문과 같은지 확인한 뒤 진행).
- 휴대폰 연결 QR·지문:

```sh
docker compose exec withalbum withalbum-server tls
```

`WITHALBUM_LAN_URL`로 정한 주소가 QR에 들어갑니다(컨테이너 안 주소 `172.x.x.x`가 아니라).

### 이미 Mac에서 쓰던 사진 보관소를 옮길 때

서버(메뉴 막대 앱 또는 `launchctl`)를 **먼저 멈추고**, 같은 폴더를 `WITHALBUM_DATA`로 지정한 뒤 `-init-storage`
없이 `docker compose up -d` 하면 됩니다. 컨테이너 안에서는 디스크 UUID를 읽을 수 없어서 그 확인만 건너뛰고
(기동 로그에 남음), 보관소 표시 파일과 볼륨 ID는 그대로 확인합니다. **Mac의 서버와 컨테이너를 절대 동시에 켜지
마세요.** 서버는 같은 보관소를 한 번에 하나만 열도록 잠그지만, Docker Desktop은 Mac과 가상 머신 사이에서 이 잠금이
통한다는 보장이 없어, 둘이 동시에 열면 사진 DB가 망가질 수 있습니다.

## 4. 격리 확인 (꼭 하세요)

서버 컨테이너와 **같은 네트워크**에서, 막혀야 하는 주소에 연결을 시도해 봅니다. 아무것도 보내지 않고 연결만 한 번씩
시도합니다.

```sh
# 예: 공유기 관리 화면, 홈캠(RTSP 554·웹 80), 이 컴퓨터 자신의 집 주소(SSH 22), 인터넷
docker compose run --rm --no-deps withalbum reach 192.168.0.1:80 192.168.0.1:443 192.168.0.20:554 192.168.0.20:80 192.168.0.10:22 1.1.1.1:443
```

| 결과 | 뜻 |
|---|---|
| `blocked` | 길이 없음 — **정상** |
| `route` | 상대가 "닫힌 포트"라고 답함 — 길이 있음, **격리 실패** |
| `OPEN` | 연결됨 — **격리 실패** |

마지막 줄이 `all blocked`면 통과입니다. `NOT ISOLATED`가 나오면:

- `compose.yaml`의 `withalbum` 서비스가 `networks: [internal]`만 갖고 있는지, `internal: true`가 있는지 확인합니다.
- **Linux에서 이 컴퓨터 자신의 주소만 열려 있다면**(Docker가 내부망에도 호스트 쪽 주소를 줄 수 있음): 호스트
  방화벽에서 내부망 대역의 들어오는 연결을 막습니다. 대역은 `docker network inspect withalbum_internal`의
  `Subnet`입니다. 예(nftables 없이 iptables):
  `sudo iptables -I INPUT -s 172.30.0.0/16 -j DROP` (재부팅 후에도 유지하려면 배포판의 방화벽 설정에 넣기).
- 홈캠·공유기 주소는 공유기 관리 화면의 "연결된 기기" 목록에서 확인할 수 있습니다.

`keys` 컨테이너는 바깥으로 나가는 것이 정상입니다(서버가 아님). 서버 쪽 확인은 위 명령(서비스 `withalbum`)으로 합니다.

정상 동작도 함께 확인합니다: 휴대폰 앱으로 연결·사진 올리기·보기, 그리고 집 밖(LTE)에서 Funnel로 접속.
Google 로그인 키는 `docker compose exec withalbum ls -l /keys`에 `google.json`·`apple.json`이 보이면 준비된 것입니다.

## 5. 공유기를 못 바꿀 때 같이 할 일

Docker는 "서버 → 홈캠"을 막습니다. "다른 기기 → 홈캠"까지 줄이려면, 공유기의 망 분리 없이도 할 수 있는 것들:

1. **홈캠 비밀번호**를 기본값에서 바꾸고, 홈캠 **펌웨어를 업데이트**합니다.
2. 홈캠·공유기의 **UPnP·원격 관리·포트포워딩을 끕니다**(위드앨범은 포트포워딩이 필요 없습니다).
3. 공유기에 **게스트 와이파이**가 있으면 홈캠을 게스트 와이파이로 옮기는 것을 검토합니다(게스트망은 보통 집 안
   기기와 서로 못 봅니다). 단, 홈캠 앱이 같은 망을 요구하면 연동이 끊길 수 있으니 확인 후에.
4. 위드앨범 서버 컴퓨터는 사진 보관 외의 일(Home Assistant, NAS 공유 등)을 같이 하지 않는 것이 좋습니다.
5. Docker Desktop·macOS(또는 Linux)·Tailscale을 자동 업데이트로 둡니다.

## 6. 운영

```sh
docker compose ps                    # 상태
docker compose logs --tail 100 withalbum
docker compose stop                  # 멈추기 (사진 보관소 잠금이 풀림)
docker compose up -d                 # 다시 시작
# 새 버전으로 (먼저 백업! 사진 폴더·TLS 키·연결 정보는 그대로)
git fetch --tags && git checkout v<새 버전>   # 릴리스 태그로 (main/develop의 git pull은 쓰지 않음)
docker compose build --pull && docker compose up -d
# 새 버전이 잘 도는지 본 뒤: 옛 버전의 이미지와 빌드 찌꺼기 지우기
docker image prune -f && docker builder prune -f
```

- **업데이트한 뒤에는 옛 이미지를 지우세요.** `docker compose build`는 새 이미지를 만들 뿐 옛것을 지우지 않아, 업데이트할
  때마다 수백 MB가 쌓입니다(AI 자동분류를 쓰면 더 큽니다). `docker system df`로 얼마나 쌓였는지 봅니다. 위 두 명령은
  이름 없는 옛 이미지와 빌드 캐시만 지웁니다. 사진·설정·실행 중인 컨테이너는 그대로이고, 이 컴퓨터의 다른 Docker
  프로그램이 남긴 이름 없는 이미지와 빌드 캐시도 함께 지워집니다(다음 빌드가 조금 오래 걸릴 뿐입니다). `prune -a`나
  `--volumes`는 붙이지 마세요.
- 로그는 컨테이너마다 최대 30MB(10MB × 3개)만 남습니다. 오래된 줄부터 지워집니다.
- 백업(M113): 관리 화면 **서버 › 백업**에서 합니다. 휴대폰·PC 어느 관리 화면이든 서버 관리자면 됩니다.
  1. 백업용 외장 디스크를 이 컴퓨터에 연결합니다(사진 보관 디스크와 다른 디스크).
  2. `.env`에 그 디스크를 적고(`WITHALBUM_BACKUP_DISK=/Volumes/<디스크 이름>`) `docker compose up -d`를 실행합니다.
  3. **백업 디스크 정하기**에서 그 디스크를 고릅니다. 서버가 디스크에 `WithAlbum Backup` 폴더를 만들고 자동 백업(매일)을 켭니다.
  4. **지금 백업**으로 첫 백업을 합니다.

  서버 컨테이너에는 **적은 디스크 하나만** 연결됩니다(`/backup-disk`). 서버가 뚫려도 다른 외장 디스크에는 닿지 않게 하려는
  것입니다. 서버는 그 디스크의 `WithAlbum Backup` 폴더에만 쓰고, 경로를 직접 적는 설정은 Docker에서 쓰지 않습니다.
  - Linux는 `/mnt/<디스크>`나 `/media/<디스크>`를 적고, 그 디스크에 컨테이너 사용자(uid 10001)가 쓸 수 있어야 합니다.
  - **백업 디스크를 꽂아 둔 채로 시작하세요.** Mac에서는 적어 둔 디스크가 없으면 Docker가 연결하지 못해 서버가 시작하지 않을 수
    있습니다(Linux에서는 서버는 시작하고 백업만 실패합니다). 디스크를 오래 빼 둘 때는 `.env`의 그 줄을 지우고
    `docker compose up -d`를 실행하세요. 사진 서버는 그대로 돌고 백업만 쉽니다.
  - 백업 디스크를 여러 개 바꿔 끼우며 쓴다면 대신 `WITHALBUM_DISKS=/Volumes`(Linux는 `/mnt`나 `/media`)를 적습니다. 꽂혀 있는
    외장 디스크를 모두 고를 수 있지만, 서버가 뚫리면 그 디스크들도 모두 지워질 수 있습니다. 새로 꽂은 디스크가 안 보이면
    `docker compose restart withalbum`.
  - 둘 다 적지 않으면 서버는 외장 디스크에 닿지 않습니다. 이때는 서버를 멈추고 호스트에서 `withalbum-server backup`을
    실행하세요([`BACKUP_RESTORE.md`](BACKUP_RESTORE.md)).
  - 복원은 아직 Docker 관리 화면에서 할 수 없습니다(서버를 멈추고 `withalbum-server restore`).

  **v0.1.0-alpha.38까지 쓰던 분**: 전에는 외장 디스크 전체(`/Volumes`)를 연결했습니다. 업데이트하기 전에 `.env`에
  `WITHALBUM_BACKUP_DISK=/Volumes/<지금 쓰는 백업 디스크 이름>`을 한 줄 적으세요. 관리 화면에서 고른 백업 폴더와 자동 백업
  설정은 그대로 이어집니다(서버가 새 자리를 찾아 바꿔 둡니다). 적지 않으면 사진 서버는 돌지만 **백업이 멈추고**, 관리 화면에
  "백업 디스크가 연결돼 있지 않아요"가 나옵니다.
- 점검: `docker compose exec withalbum withalbum-server verify`
- 외장 디스크가 빠지면 서버는 쓰기를 멈춥니다(fail closed). 디스크를 다시 연결한 뒤 `docker compose restart withalbum`.

### Tailscale Funnel과 함께 (집 밖 접속)

Tailscale은 컨테이너가 아니라 **이 컴퓨터에** 설치합니다([`FUNNEL.md`](FUNNEL.md)). `.env`에
`WITHALBUM_FUNNEL_URL=https://<기기>.<tailnet>.ts.net`을 넣고 `docker compose up -d` 한 뒤, 이 컴퓨터에서:

```sh
tailscale funnel --bg --tcp=443 --proxy-protocol=2 tcp://127.0.0.1:8788
```

edge 컨테이너가 이 컴퓨터의 `127.0.0.1:8788`에서만 받으므로, Funnel 경로는 이 컴퓨터 밖에서 직접 닿지 않습니다.
Funnel 경로에서는 지금처럼 앱 기능만 열리고 관리 화면·설치 화면은 막힙니다.

### AI 자동분류 (선택)

앱의 "분류별로 보기"에 사진 종류(음식·바다·강아지·꽃 등 35가지)를 붙이려면 분류기 컨테이너를 함께 띄웁니다:

```sh
docker compose --profile ai build classifier   # 처음과 서버를 업데이트할 때: 모델(약 370MB)을 받아 이미지에 넣음
docker compose --profile ai up -d
```

- 분류기는 **"internal" 네트워크에만** 있습니다(바깥 길 없음). 모델은 이미지를 만들 때 한 번, 고정된 버전을
  받아 SHA-256으로 확인하고 넣습니다. 돌아가는 동안 인터넷에 나가지 않습니다([`classifier/README.md`](../classifier/README.md)).
- 서버는 **자동분류를 켠 계정이 올린 사진**과, **오너가 "다른 멤버 사진도 보이기"를 켠 앨범에서 그 앨범을 볼 수
  있는 누군가가 켠 경우**의 사진만 보냅니다. 보내는 것은 미리보기(긴 변 2048 JPEG)뿐이고, 원본·계정·앨범은
  보내지 않습니다. 분류기는 아무것도 저장하지 않습니다.
- **확실한 것만 붙입니다.** 어느 종류에도 뚜렷하게 맞지 않는 사진에는 아무것도 붙지 않습니다(M139. 공개 앨범에서 잰
  정확도와 한계는 [`classifier/README.md`](../classifier/README.md)).
- 분류기 이미지를 새로 만들면 이미 분석한 사진도 새 모델로 **저절로 다시 분석**합니다. v0.1.0-alpha.41까지의 분류기
  이미지는 더 쓰지 않으므로 다시 만들어야 합니다(앱에도 안내가 나옵니다).
- 한 장씩 천천히 처리합니다(Apple Silicon에서 장당 0.5초 안팎이라 1만 장에 한두 시간, Docker 가상 머신에서는 더 걸릴
  수 있음). 메모리 한도는 `WITHALBUM_CLASSIFIER_MEMORY`(기본 1g), CPU는 `WITHALBUM_CLASSIFIER_CPUS`(기본 2).
- 끄려면 `docker compose --profile ai stop classifier`. 이미 붙은 분류는 남고(앱에서 끌 때 지울 수 있음), 새 사진은 분류되지 않습니다.

## 7. 알아 둘 점

- **로그인 시도 제한이 기기별로 나뉘지 않습니다**(집 안 연결): 서버에는 모든 집 안 연결이 edge 컨테이너 주소에서
  온 것으로 보입니다. 한 계정의 비밀번호를 5번 틀리면 그 계정만 집 안 모든 기기에서 최대 15분 막히고, 다른 가족의
  계정은 그대로 로그인됩니다. 다만 집 전체의 로그인 시도가 한꺼번에 10번을 넘으면 잠깐(6초에 한 번씩) 기다려야 합니다.
  이미 로그인된 휴대폰에는 영향이 없습니다. Funnel 경로는 실제 주소별로 나뉩니다(PROXY 헤더).
- 같은 이유로 관리 화면을 앱에서 승인할 때 브라우저의 주소는 보이지 않습니다(숫자와 브라우저 종류로 확인하세요).
- HEIC 미리보기는 Linux용 `heif-dec`(libheif)로, 동영상은 `ffmpeg`로 만듭니다(Mac의 `sips`·`avconvert` 대신).
  Mac에서 바로 실행할 때와 미리보기 화질이 조금 다를 수 있습니다.
- RAW 사진(DNG 등)의 미리보기는 파일 안에 든 JPEG입니다. 아이폰 ProRAW와 요즘 갤럭시 Expert RAW에는 들어 있습니다.
  없는 파일은 Docker에서 미리보기 없이 원본만 보관됩니다(Mac에서 바로 실행하면 `sips`가 만듭니다).
- Mac의 Docker Desktop은 Linux 가상 머신 위에서 돌아서, Mac에서 바로 실행할 때보다 사진 폴더 읽기·쓰기가
  느릴 수 있습니다. 메뉴 막대 앱은 컨테이너 서버를 관리하지 않습니다.
- 이미지는 비밀값을 갖지 않습니다. TLS 키는 사진 보관 폴더의 `.system/tls/`에 있습니다(백업 대상).

## 설정 값 (컨테이너용)

| 변수 | 뜻 |
|---|---|
| `WITHALBUM_CONTAINER=1` | 이미지가 설정. Funnel 리스너를 컨테이너 주소(`0.0.0.0:8788`)에 열 수 있게 하고, 디스크 UUID를 읽을 수 없을 때 그 확인만 건너뜀 |
| `WITHALBUM_LAN_URL` | 연결 QR에 넣을 집 주소. `https://<사설 IP>:<포트>`, 쉼표로 여러 개 |
| `WITHALBUM_OIDC_KEYS_DIR=/keys` | compose가 설정. Google·Apple 로그인 키를 이 폴더의 파일에서 읽음(`keys` 컨테이너가 씀), 서버는 외부에 묻지 않음 |
| `WITHALBUM_CLASSIFIER_URL` | compose가 `http://classifier:8790`으로 설정(M122). 분류기 컨테이너가 없으면 분류만 하지 않음 |
| `WITHALBUM_GOOGLE_CLIENT_IDS` | 비우면 위드앨범 앱의 공개 클라이언트 ID(내장), `off`면 Google 로그인 끔 |
| `WITHALBUM_ROOT=/data`, `WITHALBUM_LISTEN=0.0.0.0:8787`, `WITHALBUM_FUNNEL_LISTEN=0.0.0.0:8788` | 이미지 기본값 |
| `WITHALBUM_HEIFDEC` | `heif-dec` 경로 지정, `off`면 끔 |

명령:

| 명령 | 뜻 |
|---|---|
| `withalbum-server forward -map <받을 주소>=<보낼 주소>` | edge 컨테이너의 바이트 전달기 |
| `withalbum-server reach <주소:포트> ...` | 격리 확인: 연결을 한 번씩 시도하고 `blocked`/`route`/`OPEN` 표시 |
