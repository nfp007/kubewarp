# Logging in

kubewarp starts the login when you switch to a cluster you are not logged in to. `r` in the
menu does it for all expired clusters. [Which logins are supported](../README.md#logging-in).

For OpenShift that is `oc login -w`: the login opens in your browser, and `oc` stores the token in
the kubeconfig. The rest of this page is about Kubernetes clusters.

The menu shows the login behind the type, for example `k8s · eks`. It is read from the
kubeconfig; a cluster with a fixed token shows only `k8s`.

## Cloud and OIDC clusters (experimental)

> Written from the documentation and source code of these tools and tested only with
> stand-ins, never against a real cluster of that kind. It may not work.

kubewarp recognises the login program in the kubeconfig and starts the matching login when
you switch to a cluster you are not logged in to. If the clusters are already in
`~/.kube/config`, run `kw import ~/.kube/config`. A [team list](teams.md#logins-in-a-list) can set the login up. Otherwise
give each its own file, then run `kw import`:

| Cluster | Create the kubeconfig |
|---|---|
| EKS | `aws eks update-kubeconfig --name <cluster> --kubeconfig ~/.kube/config.<name>` |
| GKE | `KUBECONFIG=~/.kube/config.<name> gcloud container clusters get-credentials <cluster> --location <location>` |
| AKS | `az aks get-credentials -g <group> -n <cluster> -f ~/.kube/config.<name>`, then `kubelogin convert-kubeconfig -l azurecli --kubeconfig ~/.kube/config.<name>` |
| OIDC | the file your administrator gives you, with `kubectl oidc-login` in it |

| Login program in the kubeconfig | Login kubewarp runs | Good to know |
|---|---|---|
| `aws`, `aws-iam-authenticator` | `aws sso login` or `aws login`, with the profile of the kubeconfig | which one is taken from the error `aws` prints; access keys have no login |
| `gke-gcloud-auth-plugin` | `gcloud auth login` (`gcloud auth application-default login` if the kubeconfig uses those credentials) | changes the active account of `gcloud` |
| `kubelogin`, mode `azurecli` | `az login` (with the tenant, if set) | the recommended mode for AKS |
| `kubelogin`, mode `azd` | `azd auth login` | |
| `kubelogin`, mode `devicecode` or `interactive` | none of its own: `kubelogin` signs you in | status: see below |
| `kubelogin`, other modes | none | service identities |
| `kubectl oidc-login` | none of its own: it signs you in | status: see below |

Programs that sign you in by themselves open a browser whenever they are called without a
valid login. So kubewarp does not call them for the menu: it only asks the server whether
it answers and shows `reachable`. Your login is checked when you switch to the cluster.

Clusters that share a login, such as an AWS profile, need it once.

## Login programs in a kubeconfig

A kubeconfig can name a program that `oc` and `kubectl` run to log in. kubewarp shows it when
you import the file (`runs`) and in the manage menu. A program that a [team list](teams.md#logins-in-a-list)
sets up is always one of the first row.

| Program | What kubewarp does |
|---|---|
| `aws`, `aws-iam-authenticator`, `gke-gcloud-auth-plugin`, `kubelogin`, `kubectl oidc-login`, used in the usual way | runs it |
| any other, such as `tsh` or a script | does not run it until you allow it: the background check only asks whether the server answers |
| a known name with another path, or with settings that make it run something else | treated like any other |

The first time you switch to such a cluster, kubewarp shows the whole command and asks. "Do not
run it" is preselected and does not switch. Your answer is kept for that cluster (`program:` in
`config.yaml`) until the command, its arguments or its settings change. Without a terminal,
nothing is run or switched. This covers what kubewarp starts: `oc` or `kubectl` that you run
yourself with such a file run the program without asking.
