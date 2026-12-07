# Linux / Raspberry Pi 설치 (고급 · 실험판)

> **상태:** 실행 파일은 매 릴리스에 함께 나가지만, 실제 Linux PC·Raspberry Pi에서의 설치·자동 시작·디스크 분리·업데이트는 아직 사람이 검증하지 않았습니다(크로스빌드와 코드 시험만 통과). 가장 쉬운 기본 경로는 Mac입니다([`INSTALL_MACOS.md`](INSTALL_MACOS.md)). Docker로 서버를 집 안 다른 기기와 떼어 놓으려면 [`DOCKER.md`](DOCKER.md).

서버는 Mac과 같은 프로그램입니다: 로그인(Argon2id 비밀번호·기기 세션·2단계 인증), 앨범 권한, 집 안 LAN(TLS + 지문 고정), 백업·복원, 관리 화면을 모두 씁니다.

## 1. 파일 고르기

| 컴퓨터 | 파일 |
|---|---|
| Intel/AMD 64비트 Linux | `withalbum-server_<버전>_linux_amd64.tar.gz` |
| Raspberry Pi OS 64비트 등 ARM64 | `..._linux_arm64.tar.gz` |
| Raspberry Pi OS 32비트(ARMv7) | `..._linux_armv7.tar.gz` |

```sh
V=0.1.0-alpha.24; A=linux_arm64
curl -LO https://github.com/aaaicu/withalbum/releases/download/v$V/withalbum-server_${V}_${A}.tar.gz
curl -LO https://github.com/aaaicu/withalbum/releases/download/v$V/checksums.txt
sha256sum -c checksums.txt --ignore-missing
mkdir withalbum && tar -xzf withalbum-server_${V}_${A}.tar.gz -C withalbum && cd withalbum
```

서버는 root로 실행하지 않습니다(root면 기동을 거부). 일반 사용자 계정으로 진행하세요.

## 2. 처음 설치 — 설치 화면

```sh
./withalbum-server
```

저장소가 없으면 서버는 **이 컴퓨터의 루프백(127.0.0.1:8787)에서만** 설치 모드로 뜨고 터미널에 12자리 설치 코드를 보여 줍니다(30분, 5번 틀리면 잠김 — 다시 시작하면 새 코드).

- 모니터가 있는 PC: 브라우저로 `http://127.0.0.1:8787/setup`
- 모니터 없는 서버·Raspberry Pi: 다른 컴퓨터에서 SSH 터널로 엽니다.
  ```sh
  ssh -L 8787:127.0.0.1:8787 <사용자>@<서버 주소>    # 그다음 내 컴퓨터 브라우저에서 http://127.0.0.1:8787/setup
  ```

설치 화면에서 저장 폴더(홈 폴더 또는 직접 입력한 경로 — 외장 디스크는 **마운트된 상태에서** 그 안의 폴더)를 고르고 관리자 이메일·비밀번호를 정합니다. 고른 저장소는 `~/.config/WithAlbum/server.json`(또는 `WITHALBUM_CONFIG`)에 기록되어 다음 실행과 콘솔 명령이 같은 저장소를 씁니다. 그 디스크가 없으면 서버는 다른 곳에 새 저장소를 만들지 않고 종료합니다.

콘솔로만 하려면: 빈 폴더를 직접 만들고 `WITHALBUM_ROOT=<폴더> ./withalbum-server -init-storage` → `WITHALBUM_ROOT=<폴더> ./withalbum-server admin init -login <관리자 이메일>`.

## 3. 집 안 휴대폰 연결 (LAN · TLS)

평문 HTTP는 루프백에서만 열립니다. 휴대폰이 접속하려면 관리자가 있는 상태에서 사설 IP로 TLS를 켭니다.

```sh
hostname -I                                     # 이 컴퓨터의 집 주소 (예: 192.168.0.20)
WITHALBUM_LISTEN=192.168.0.20:8787 ./withalbum-server -tls -allow-lan
./withalbum-server tls                          # 공개키 지문과 연결 QR 정보 (실행 중에도 가능)
```

- 사설 IP(192.168.x.x·10.x.x.x·172.16–31.x.x) 또는 와일드카드만 허용, 공인 IP·호스트 이름은 거부합니다.
- 첫 기동 때 자체 서명 인증서(`.system/tls/server.pem`)가 생기고, 앱은 그 공개키 지문으로만 서버를 믿습니다. 브라우저는 경고를 보여 주니 지문을 확인하고 진행하세요.
- 관리 화면은 `https://192.168.0.20:8787/`. 백업 폴더 지정·복원처럼 이 컴퓨터에서만 되는 기능은 SSH 터널(`-L 8787:127.0.0.1:8787`과 루프백 리스너)로 여세요.
- 공유기에서 포트포워딩하지 마세요. 집 밖 연결은 [`FUNNEL.md`](FUNNEL.md).

## 4. 로그인 없이 자동 시작 (systemd)

```sh
bash scripts/install-linux.sh ./withalbum-server <저장소 폴더>      # systemd --user 서비스
loginctl enable-linger "$USER"                                     # 로그인하지 않아도 계속 실행 (관리자 권한 필요할 수 있음)
```

`install-linux.sh`는 저장소 폴더를 `WITHALBUM_ROOT`로 고정한 사용자 서비스를 만듭니다. 서비스는 처음에 이 컴퓨터에서만(`WITHALBUM_LISTEN=127.0.0.1:8787`) 열립니다. LAN으로 제공하려면 서비스 파일(`~/.config/systemd/user/withalbum-server.service`)에서 `ExecStart=` 줄 끝에 ` -tls -allow-lan`을 붙이고 `Environment=WITHALBUM_LISTEN=`을 집 주소(예: `192.168.0.20:8787`)로 바꾼 뒤 `systemctl --user daemon-reload && systemctl --user restart withalbum-server`. systemd가 없는 NAS에서는 스크립트를 쓰지 말고 그 기기의 방식으로 실행 파일을 직접 실행하세요.

## 5. 백업 · 업데이트

- 백업은 **다른 디스크**에: 관리 화면 → 백업·복구, 또는 `withalbum-server backup -to <폴더>`. 자세히: [`BACKUP_RESTORE.md`](BACKUP_RESTORE.md).
- 업데이트: 백업 → 서버 멈춤(`systemctl --user stop withalbum-server`) → 새 실행 파일로 교체 → 시작. DB 변경은 시작할 때 스스로 적용되고, 릴리스 노트에 변경 여부가 적혀 있습니다.
- 외장 디스크가 빠지면 서버는 쓰기를 멈춥니다(503). 다시 연결한 뒤 서버를 다시 시작하세요.

## 알려진 한계

- HEIC·영상 미리보기는 `heif-dec`/`ffmpeg`가 설치돼 있을 때만 만듭니다(없으면 원본만 보관). Linux에서의 외부 도구 동작은 미검증입니다.
- 디스크 UUID는 `/dev/disk/by-uuid`가 있을 때만 기록합니다(없는 파일 시스템은 볼륨 표식과 장치 번호로만 구분).
- 설치 화면의 디스크 목록은 macOS만 보여 주고, Linux는 경로를 직접 입력합니다.
