# M6: motor do WAF

**Objetivo:** regras simples rodando no Caddy, que nunca travam o servidor nem o dono.

## Uma regra

```json
{
  "id": "r_01",
  "name": "Admin only from Brazil",
  "enabled": true,
  "when": [
    { "field": "path", "op": "starts_with", "value": "/admin" },
    { "field": "country", "op": "is_not", "value": "BR" }
  ],
  "hosts": [],
  "action": "block",
  "expires_at": null
}
```

- Campos: `ip` (aceita faixa), `country`, `path`, `user_agent`, `method`. Todas as condições precisam bater. Para "ou", crie outra regra.
- Ações: `allow`, `block`, `record`. `slow_down` chega no M8.
- De cima para baixo, a primeira `allow` ou `block` decide. `record` marca e segue adiante.
- Modos do WAF: `off`, `record` (nada é bloqueado) e `block`.

## Proteções obrigatórias

1. **Config recusada não trava deploy.** O plugin tenta com o WAF; se o Caddy recusar, aplica sem as regras novas, mantém as últimas boas e devolve o erro. Ingress e deploy seguem.
2. **Sem base de países, a regra de país sai da config** e aparece como inativa, com o motivo.
3. **Ninguém se tranca fora.** Nunca passam pelo WAF: `/.well-known/acme-challenge/`, a porta da API do controller e o host da webui, quando ela roda no mesmo servidor.
4. **Chave geral:** `vd waf off`, direto no servidor.
5. **`expires_at` é do controller**, que retira a regra e recarrega.

## Tarefas

1. voodu-caddy: imagem com `caddy-maxmind-geolocation`; base montada em `/opt/voodu/traffic/geo`; tradução das regras em rotas com `group`, antes das rotas dos apps; `log_append` com `waf` e `waf_seen`; 403 com a página de erro do Voodu.
2. clowk-voodu: CRUD e ordem em `/api/pat/v1/traffic/waf`, com escopo `traffic`, validação e trail; regra e resultado gravados em cada requisição.
3. `POST /traffic/waf/test`: aplica a regra às requisições das últimas 24h e devolve quantas bateriam. Usa a mesma lógica da regra real.
4. Protections prontas, versionadas no plugin: **Scanner paths** e **Attack tools**.
5. CLI: `vd waf status`, `off`, `record`, `block`.

## Testes

- Tabela de paths com truques: `%2e`, maiúsculas, `//`, `/./`, `;`.
- Regra inválida e base ausente, com um ingress novo aplicado na mesma hora.
- `record` com 200 regras não muda nenhuma resposta.
- O teste da regra e o Caddy concordam no mesmo conjunto de requisições.

## Pronto quando

- Uma semana em `record` nos dois servidores, sem marcar acesso legítimo seu. Só então `block`.
