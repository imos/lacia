# Kubernetesで動かす

わたしのサーバーを、KubernetesのPodで動かす手順です。公式に動作を確かめているのは、MacのDocker DesktopのKubernetesです。ほかのクラスタでも、同じひな形（`deploy/kubernetes/base`）に、その環境の差分を重ねて動かせます。

Kubernetesを使わずに、Mac、Linux、Windowsで直接動かす形も、これまでどおり使えます。手元のアプリやログイン済みのブラウザーを使う作業は、直接動かす形でしかできません。どちらから始めるかは、次のように選んでください。

- 1台の端末で使い始めるなら、[導入の案内](install-guide.md)の直接動かす形がいちばん簡単です。
- 会話やログインを手元の環境から切り離したいとき、クラスタで動かしたいときは、この文書の形を使います。

## 中身

ひな形は、1つのPodと、そのボリュームと、クラスタの中だけのServiceです。

| もの | 中身 |
| --- | --- |
| `runtime`のコンテナー | `lacia serve`と、会話（Codex、Claude Code）を動かします。イメージは`ghcr.io/imos/lacia-runtime`です |
| `browser`のコンテナー | Xpraの画面の上でChromiumを動かします。Webの「ブラウザー」のページに映り、そこでサイトにログインできます。イメージは`ghcr.io/imos/lacia-browser`です |
| `lacia-records` | 記録のリポジトリーです（`/records`） |
| `lacia-state` | `runtime`のコンテナーのホームです（`/state/home`）。`lacia`の実行ファイル、設定、サーバーの状態と、Codex、Claude Code、`gh`のログインと会話の状態を置きます |
| `lacia-browser` | Chromiumのプロファイル（サイトへのログインの状態）です |
| Service `lacia` | `kubectl port-forward`でつなぐためのものです |

イメージは、amd64とarm64の両方で作っています。イメージには`lacia`も設定も入っていません。Podが最初に起動したときに、公開のリリースから`lacia`を取得し、チェックサムを確かめてから`lacia-state`に置きます。

サーバーは、Podの中の`127.0.0.1:8080`だけで待ち受けます。`kubectl port-forward`の接続はここへ届きますが、ほかのPodからはつながりません。port-forwardで開いたWebの画面は、手元で直接動かしているときと同じく、認証なしで使えます。スマホやほかの端末から開きたいときは、その環境の差分で、認証の付いたIngressなどを足してください。

## Docker Desktopで動かす

`deploy/kubernetes/docker-desktop`は、Docker DesktopのKubernetes向けの差分です。記録のリポジトリーを、Macのディレクトリーにそのまま置きます。Finderやエディターで、`local/`や成果物のファイルを直接見たり直したりできます。

サーバーの状態、ログイン、会話の状態、Chromiumのプロファイルは、Docker DesktopのVMの中のボリュームに置きます。理由は、下の「Macのディレクトリーに置くもの、置かないもの」にあります。

### Kubernetesを有効にする

Docker Desktopの設定の「Kubernetes」で、「Enable Kubernetes」を有効にします。`kubectl --context docker-desktop get nodes`で、1台のノードが`Ready`になれば準備ができています。この文書の`kubectl`には、ほかのクラスタを操作しないよう、いつも`--context docker-desktop`を付けています。

VMのメモリーは、6 GiB以上を割り当ててください。

### 記録を用意する

記録のリポジトリーを、Macのディレクトリーにクローンします。Docker Desktopは、指定しなければ`/Users`の下を共有しています。

```sh
git clone git@github.com:<あなた>/<記録のリポジトリー>.git ~/lacia-records
```

記録のリポジトリーをまだ持っていないときは、Macで`lacia setup`を実行して作るか、空のリポジトリーに`.lacia/config.json`を置きます。

```sh
mkdir -p ~/lacia-records/.lacia && cd ~/lacia-records
git init -b main
printf '{"format":2,"user":"あなたの呼び名"}\n' > .lacia/config.json
git add -A && git commit -m '記録を始める'
```

### 自分の差分を作って、適用する

`deploy/kubernetes/docker-desktop`を手元の別の場所に写し、`records.yaml`の`path`を、記録のディレクトリーの絶対パスに書き換えます。写した`kustomization.yaml`の`../base`は、本体のタグを付けたURL（`https://github.com/imos/lacia-system//deploy/kubernetes/base?ref=<バージョン>`）に書き換えます。

```sh
kubectl --context docker-desktop apply -k <写したディレクトリー>
kubectl --context docker-desktop -n lacia rollout status deploy/lacia
```

Podの中のサーバーのログは、次のように読めます。

```sh
kubectl --context docker-desktop -n lacia exec deploy/lacia -c runtime -- tail -f /state/home/.lacia/logs/serve.log
```

### ログインする

会話に使う道具へ、Podの中でログインします。どれもログインの情報は`lacia-state`に残り、Podを作り直しても消えません。

```sh
kubectl --context docker-desktop -n lacia exec -it deploy/lacia -c runtime -- codex login --device-auth
kubectl --context docker-desktop -n lacia exec -it deploy/lacia -c runtime -- claude
kubectl --context docker-desktop -n lacia exec -it deploy/lacia -c runtime -- gh auth login
```

記録をGitHubへプッシュするときは、`gh auth setup-git`を実行し、設定に`git-sync = true`を足します（下の「設定を変える」）。

### 開く

```sh
kubectl --context docker-desktop -n lacia port-forward service/lacia 18190:80
```

動かしているあいだ、手元のブラウザーで`http://127.0.0.1:18190/` を開けます。Macの`lacia`コマンドからこのサーバーを使うときは、[別の環境でサーバーを動かす](server.md)の手順で、手元の記録を読み取り専用のコピーにします。

## Macのディレクトリーに置くもの、置かないもの

Docker DesktopのKubernetesでMacのディレクトリーをつなぐと、ファイルはVMとのあいだの共有（VirtioFS）を通ります。2026-12-04に、Docker Desktop 4.57.0（Apple Silicon、Kubernetes v1.34.1）で次のことを確かめました。

| 確かめたこと | 結果 |
| --- | --- |
| Podが書いたファイルと、Macで書いたファイル | すぐ相手から見えます。Macで直したタスクは、サーバーのファイルを読み直す間隔（10秒）で反映されます |
| Gitの速さ | ふだんの`git status`は、VMの中と同じく0.1秒ほどです。4,000ファイルをまとめて追加してコミットすると、VMの中の0.2秒に対して5秒ほどかかります |
| Gitのロック | Gitのロックのファイル（`.git/index.lock`）は、MacとPodのどちらが作っても相手に見えます。両側から同時にコミットすると、片方が「index.lockがある」と失敗しますが、リポジトリーは壊れません |
| `flock`と`fcntl`のロック | 同じコンテナーの中でも働きません。VMの中のボリュームでは働きます |
| SQLite（WAL） | 4つのプロセスから同時に書くと、データベースが壊れました。VMの中のボリュームでは壊れません |
| ファイルの持ち主 | Podの中からは、どのファイルも、見ているユーザーの持ち物に見えます。uidで読み書きを分けることはできません。Macでは、すべてMacのユーザーの持ち物になり、パーミッションは保たれます |
| 大文字と小文字 | 区別されません（Macのデフォルト）。Gitは`core.ignorecase`を自動で`true`にします |

そのため、Macのディレクトリーには記録のリポジトリーだけを置き、SQLiteとロックを使うもの（サーバーの状態、CodexとClaude Codeの会話、Chromiumのプロファイル）は、VMの中のボリュームに置いています。ログインの情報も、会話の状態と同じ場所にあるので、VMの中です。Macのほかのアプリからは見えません。

記録のリポジトリーを使うときは、次の点に気をつけてください。

- 記録の中で、SQLiteのデータベースや、ロックで守るファイルを使わないでください。`local/`も同じです。`lacia`自身も、記録の中ではロックを取りません。組織パックの記録を守るロックは、状態のディレクトリー（`$LACIA_HOME/state/locks/`）に置きます。定期タスクの結果を記録に書くときは、サーバーがプロセスの中のロックでも順番を守るので、Macのディレクトリーでも書き込みが重なりません。
- Macで直したファイルは、サーバーが`git-sync`でコミットします。Macでコミットやプルをするときは、サーバーとぶつかると片方が失敗するので、失敗したらやり直してください。
- 同じ記録で、Macの`lacia serve`とPodのサーバーを同時に動かさないでください。
- Spotlightが記録を索引に入れます。Time Machineを使っていれば、記録も控えに入ります。

## VMの中のデータのバックアップ

Docker Desktopの「Reset Kubernetes cluster」とアンインストールでは、VMの中のボリューム（`lacia-state`と`lacia-browser`）が消えます（[Docker Desktopの資料](https://docs.docker.com/desktop/settings-and-maintenance/settings/)）。Macのディレクトリーにある記録は残ります。

大きく作り替える前と、ときどき、Macで`lacia backup`を実行して、`lacia-state`のバックアップを取ってください。`kubectl exec`でPodの中の`/state/home`を`tar`にまとめ、Macの`~/.lacia/backups/docker-desktop-lacia/`へ書きます。ディレクトリーは自分だけが読める0700で、ファイルは0600です。中にログインの情報が入るので、iCloudやDropboxが同期する場所には移さないでください。

```sh
lacia backup
```

- 会話のSQLiteを書きかけで写さないよう、依頼が動いているときや、この5分にコマンドを使った会話があるときは、取らずに止まります。サーバーを止めてあるときや、急ぐときは`--force`を付けます。
- 取ったあとに、ファイルを最後まで読んで、壊れていないことを確かめます。途中で失敗したものは残しません。
- 新しいものから7つを残し、古いものを消します。数は`--keep`で変えられます。
- 別のcontextや名前空間のときは、`--context`、`--namespace`、`--deployment`で指定します。

戻すときは、`lacia restore`を使います。`--yes`を付けないと、戻すファイルと戻す先を表示するだけです。

```sh
lacia restore            # いちばん新しいバックアップと、戻す先を表示します
lacia restore --yes      # サーバーを止めて戻し、起動し直します
lacia restore --file ~/.lacia/backups/docker-desktop-lacia/state-20261205-093000.tgz --yes
```

`lacia restore --yes`は、Deploymentを0台にし、`lacia-state`をつないだ一時的なPod（`lacia-restore`）で展開してから、もとの台数に戻します。一時的なPodは、Deploymentの`runtime`のコンテナーと同じイメージと、同じユーザーで動かします。いまの`/state/home`は消さずに`/state/home.before-restore-<日時>`へ移すので、戻したあとで動くことを確かめたら、消してかまいません。展開の前に失敗したときは、もとのままサーバーを起動し直します。展開の途中で失敗したときは、サーバーを止めたままにするので、表示に沿って確かめてから起動してください。

Chromiumのプロファイルは、バックアップを取らずに、消えたらサイトにログインし直す形にしています。

## 設定を変える

サーバーの設定は、ひな形の`lacia.conf`です。変えるときは、自分の差分で、同じ名前のConfigMapを置き換えます。

```yaml
configMapGenerator:
  - name: lacia
    behavior: merge
    files:
      - lacia.conf
```

設定の項目は、[設定の一覧](design/settings.md)にあります。`root`、`state`、`addr`、`browser-screen`、`browser-cdp`は、ひな形のパスとポートに合わせてあるので、そのまま残してください。

## 更新する

`lacia`を新しいリリースにするときは、いまの実行ファイルを1つ前のものとして残してから、Podを起動し直します。起動したPodが、最新のリリースを取得します。新しいものが起動に3回続けて失敗すると、1つ前のものに戻ります。

```sh
kubectl --context docker-desktop -n lacia exec deploy/lacia -c runtime -- sh -c 'mv "$LACIA_HOME/bin/lacia" "$LACIA_HOME/bin/lacia.previous"'
kubectl --context docker-desktop -n lacia rollout restart deploy/lacia
```

イメージを新しくするときは、自分の差分の`images`のタグを変えて、適用し直します。

## ほかのクラスタで動かす

`deploy/kubernetes/base`は、デフォルトのStorageClassのボリュームを3つ使います。記録もボリュームに置くので、ほかの環境では、記録のリポジトリーを`kubectl exec`でクローンしてください。

```sh
kubectl -n <名前空間> exec -it deploy/lacia -c runtime -- git clone <記録のリポジトリー> /records
```

その環境に合わせた差分（名前空間、StorageClass、資源の量、Ingressと認証、通信の規則、イメージを取るための認証）は、それぞれの環境の側で、このひな形の上に重ねてください。本体には、特定の組織の値を置きません。

## 会話を別のコンテナーで動かす

ひな形では、`runtime`のコンテナーの中で、`lacia serve`と会話が一緒に動きます。会話がメモリーを使い切ると、コンテナーの上限で`lacia serve`まで止められることがあります。会話を同じPodの別のコンテナーで動かすと、止められるのは会話のコンテナーだけになり、Webと記録は動き続けます。サーバーのコンテナーにlivenessを付けても、会話は巻き込まれません。仕組みは、[会話をサーバーとは別の場所で動かす](design/requests.md#会話をサーバーとは別の場所で動かす)にあります。

自分の差分で、次のようにします。

- `runtime`と同じイメージで、`agents`のコンテナーを足し、`/usr/bin/tini -- lacia agents`を動かします。`tini`は、会話が残した子のプロセスを片づけます。`lacia agents`が終わると、コンテナーごと起動し直されます。
- 2つのコンテナーに、同じ`LACIA_AGENTS_SOCKET`（例：`/run/lacia/agents/agents.sock`）を渡します。2つのコンテナーが共有するemptyDir（例：`/run/lacia`）をつなぎ、その中のディレクトリーにソケットを置きます。`lacia agents`が、そのディレクトリーを持ち主だけが入れる形で作ります。emptyDirそのものは、だれでも入れるディレクトリーなので、ソケットを直接は置けません。
- `agents`のコンテナーには、`runtime`と同じ利用者、同じ環境変数（`HOME`、`PATH`、`LACIA_HOME`など）、同じボリュームを、同じパスでつなぎます。会話は、記録とホームのファイルを直接読み書きするからです。
- Codexのソケットは、一時ディレクトリーに置かれることがあります。`/tmp`も、2つのコンテナーで共有するemptyDirにします。
- メモリーの上限は、`agents`のコンテナーに大きく、`runtime`のコンテナーに小さく付けます。

```yaml
# The containers and volumes to add to the Deployment, in an overlay.
containers:
  - name: runtime
    env:
      - {name: LACIA_AGENTS_SOCKET, value: /run/lacia/agents/agents.sock}
    volumeMounts:
      - {name: agents-socket, mountPath: /run/lacia}
      - {name: shared-tmp, mountPath: /tmp}
  - name: agents
    image: lacia-runtime
    command: [/usr/bin/tini, --, sh, -c, 'exec "$LACIA_HOME/bin/lacia" agents']
    env:  # the same as runtime, and:
      - {name: LACIA_AGENTS_SOCKET, value: /run/lacia/agents/agents.sock}
    volumeMounts:  # the same as runtime
      - {name: agents-socket, mountPath: /run/lacia}
      - {name: shared-tmp, mountPath: /tmp}
volumes:
  - {name: agents-socket, emptyDir: {medium: Memory, sizeLimit: 1Mi}}
  - {name: shared-tmp, emptyDir: {sizeLimit: 2Gi}}
```

`lacia agents`は、`runtime`のコンテナーが`lacia`を取得したあとに、同じ実行ファイルを使います。Podが最初に起動したときは、取得が終わるまで`agents`のコンテナーが何度か起動し直すことがあります。

この形は、2026-12-05に、ほかのクラスタの試しのPodで、テスト用のプログラムを使って確かめました（[会話をサーバーとは別の場所で動かす](design/requests.md#会話をサーバーとは別の場所で動かす)）。Docker Desktopと、このひな形に重ねた形と、本物のCodexとClaude Codeでは、まだ確かめていません。

## まだ確かめていないこと

- Webの「ブラウザー」のページで、Xpraの画面が実際のブラウザーに描画されるか（2026-12-04には、port-forwardを通してXpraのHTMLが返ることまで確かめました）
- Codex、Claude Code、`gh`のログインと、ログインしたあとの最初の依頼
- WindowsとLinuxのDocker Desktopと、Docker Desktop以外のKubernetes
- Macがスリープから戻ったあとの、port-forwardのつなぎ直し
