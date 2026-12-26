# M6: motor do WAF

**Objetivo:** regras simples rodando no Caddy, que nunca travam o servidor nem o dono.

## Fluxo

```
Tela → Rails (banco primary) → job → controller via PAT → etcd embutido → plugin → Caddy (memória)
```

- O **Rails é a fonte** das regras.
- O **etcd embutido** do controller, que grava em bolt, guarda a cópia do servidor. Não há um segundo banco.
- O **Caddy recebe a config pronta** e decide em memória. Ele não consulta o etcd a cada requisição: isso exigiria um módulo próprio, somaria latência e prenderia os sites ao controller.
- Com a webui e o controller fora do ar, o WAF continua.

## Uma regra

No Rails, tabela `waf_rules`: `org_id`, `position`, `enabled` e a definição em um campo JSON. Sem virtual columns, porque o banco `primary` pode ser SQLite ou Postgres.

```json
{
  "id": "r_01",
  "name": "Admin only from Brazil",
  "when": [
    { "field": "path", "op": "starts_with", "value": "/admin" },
    { "field": "country", "op": "is_not", "value": "BR" }
  ],
  "servers": [],
  "hosts": [],
  "action": "block",
  "expires_at": null
}
```

- Campos: `ip` (aceita faixa), `country`, `path`, `browser`, `method`. Todas as condições precisam bater. Para "ou", crie outra regra.
- Ações: `allow`, `block`, `record`. `slow_down` chega no M8.
- De cima para baixo, a primeira `allow` ou `block` decide. `record` marca e segue adiante.
- Modos do WAF: `off`, `record` (nada é bloqueado) e `block`.

## Envio

1. O job envia a **lista completa** de cada servidor, com número de versão: `PUT /api/pat/v1/traffic/waf`. Repetir não causa problema, e uma versão antiga nunca sobrescreve uma nova.
2. O controller valida, aplica no Caddy e só então responde com a versão aplicada ou o erro por regra.
3. O Rails guarda por servidor: `pending`, `applied` ou `failed`, com o motivo.
4. Falha de rede: novas tentativas com espera crescente. Uma checagem periódica compara a versão e reenvia se for diferente.

## Proteções obrigatórias

1. **Config recusada não trava deploy.** O plugin tenta com o WAF; se o Caddy recusar, mantém as últimas regras boas e devolve o erro. Ingress e deploy seguem.
2. **Sem base de países, a regra de país sai da config** e aparece como inativa, com o motivo.
3. **Ninguém se tranca fora.** Nunca passam pelo WAF: `/.well-known/acme-challenge/`, a porta da API do controller e o host da webui, quando ela roda no mesmo servidor.
4. **`vd waf off` vence o job.** Desligado no servidor, o controller continua recebendo as regras, mas não aplica. Só volta com `vd waf on` ou um "Turn on" explícito na tela.
5. **`expires_at` é do controller.** A regra sai na hora certa mesmo sem a webui.

## Tarefas

1. voodu-caddy: imagem com `caddy-maxmind-geolocation`; base montada em `/opt/voodu/traffic/geo`; tradução das regras em rotas com `group`, antes das rotas dos apps; `log_append` com `waf` e `waf_seen`; 403 com a página de erro do Voodu.
2. clowk-voodu: `PUT` e `GET /api/pat/v1/traffic/waf`, com escopo `traffic`, validação, etcd e trail. Resultado da regra gravado em cada requisição do NDJSON.
3. voodu-webui: modelos, `WafSyncJob` por servidor e status.
4. Protections prontas, versionadas no plugin: **Scanner paths** e **Attack tools**.
5. CLI: `vd waf status`, `off` e `on`.

## Testes

- Tabela de paths com truques: `%2e`, maiúsculas, `//`, `/./`, `;`.
- Regra inválida e base ausente, com um ingress novo aplicado na mesma hora.
- `record` com 200 regras não muda nenhuma resposta.
- Dois envios fora de ordem: vale a versão mais nova.
- `vd waf off`, depois o job: continua desligado.
- Regra vence com a webui desligada.

## Pronto quando

- Uma semana em `record` nos dois servidores, sem marcar acesso legítimo seu. Só então `block`.
