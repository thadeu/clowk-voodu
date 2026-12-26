# Traffic: plano de execução

Traffic mostra quem acessa os hosts do Voodu e deixa bloquear o que não presta, sem abrir a Cloudflare.
São três áreas: **Traffic Analytics**, **Traffic WAF** e **Traffic Configurations**.

Telas: https://claude.ai/artifact/8cs12Ff56QvX7G68jzD9QY

## Ordem

| # | Milestone | Repositório | Depende de |
|---|---|---|---|
| [M1](m1-caddy-traffic-log.md) `[ ]` | Log de tráfego com IP, User-Agent e sem query string | voodu-caddy | — |
| [M2](m2-privacy-terms.md) `[ ]` | Privacy e Terms: LGPD e leis dos EUA | clowk-voodu/docs, clowk-lp | — |
| [M3](m3-collect-store-api.md) `[ ]` | Coleta, país, armazenamento e API | clowk-voodu | M1 |
| [M4](m4-analytics-screen.md) `[ ]` | Tela Traffic Analytics | voodu-webui | M2, M3 |
| [M5](m5-configurations.md) `[ ]` | Traffic Configurations | os três do Voodu | M4 |
| [M6](m6-waf-engine.md) `[ ]` | Motor do WAF: allow, block, record | voodu-caddy, clowk-voodu | M5 |
| [M7](m7-waf-screen.md) `[ ]` | Telas do WAF | voodu-webui | M6 |
| [M8](m8-rate-limit.md) `[ ]` | Slow down e "Only through Cloudflare" | os três do Voodu | M7 |
| [M9](m9-alerts.md) `[ ]` | Alertas de tráfego | voodu-webui | M4 (o do WAF pede M7) |

M1 e M2 podem andar juntos. **M2 precisa estar no ar antes de a coleta de IP ligar em produção.**
M4 já entrega valor sozinho. O WAF começa só depois de a coleta rodar alguns dias, porque é ela que mostra o que bloquear.

## Decisões fechadas

- O IP completo fica 24h, só no servidor. A webui lê ao vivo e não grava.
- Cada requisição fica 7 dias, com limite de disco. Os totais por hora ficam 30 dias.
- Em 30 dias, só dá para filtrar por host, país e response.
- O país vem de uma base local (DB-IP Lite), com o link de atribuição que a licença pede.
- Sem token da Cloudflare na webui.
- No plano Free, a tela mostra só 24h.

## Decisões que este plano toma (diga se quiser outra)

1. **Arquivos NDJSON em `/opt/voodu/traffic`**, o mesmo formato que as métricas já usam, sem dependência nova. SQLite foi medido e não compensou (tabela abaixo).
2. **As regras do WAF moram no controller de cada servidor.** A webui só edita. Se ela cair, o WAF continua.
3. **Escopo novo de PAT: `traffic`.** Ele libera ver IPs, mudar configurações e editar regras. Os totais, sem IP, continuam no `read`. Quem já tem PAT precisa criar outro para usar o Traffic inteiro.
4. **Tudo nasce desligado para quem atualiza.** Coleta, HTTP para HTTPS e WAF só ligam por escolha.
5. **Cores:** 4xx em âmbar e 5xx em vermelho, como já é na webui. "Block" também em vermelho, uma exceção à regra "vermelho só para erro", a registrar no CLAUDE.md da webui.

## O que foi provado antes de escrever

Teste em um Caddy 2.11.4 compilado com os módulos de hoje mais `caddy-maxmind-geolocation` v1.0.3 e `caddy-ratelimit` v0.1.0. Não foi testado em um servidor real.

| Pergunta | Resultado |
|---|---|
| Bloqueia por path, User-Agent e país, com o IP real vindo do proxy? | Sim, 403 |
| `/%2eenv`, `/.ENV` e `//.env` escapam da regra? | Não, todos deram 403 |
| "A primeira regra que bate decide" funciona? | Sim, com rotas no mesmo `group` |
| Dá para só registrar, sem bloquear? | Sim, com `log_append`, sem módulo extra |
| O limite por IP sobrevive ao reload da config? | Sim |
| Custa latência? | Sem diferença com 5 regras; cerca de 0,06 ms a mais com 200 (uma medição, em loopback) |
| Uma regra inválida derruba o site? | Não, mas **o Caddy recusa a config inteira** |
| E se faltar a base de países? | **Também recusa a config inteira** |
| Um site parado gira o log de 1 em 1 hora? | Só com `roll_minutes`; com `roll_interval` o arquivo fica parado |

### NDJSON ou SQLite

Montar a tela inteira (totais, visitantes e sete listas), com dados gerados e 2 núcleos, uma medição:

| Requisições em 7 dias | NDJSON | SQLite |
|---|---|---|
| 52 mil (o volume atual), sem filtro | 109 ms | 231 ms |
| 52 mil, três filtros | 88 ms | 80 ms |
| 1 milhão, sem filtro | 2,4 s | 6,4 s |
| 1 milhão, três filtros | 1,6 s | 1,2 s |
| Disco com 1 milhão | 22 MB com gzip | 137 MB |
| Binário | sem mudança | cerca de 5,6 MB a mais |

O SQLite só ganha com filtros, e por pouco. Rever se um servidor passar de 1 milhão de requisições em 7 dias.

### Cuidado do WAF

As duas recusas do Caddy definem o cuidado principal do M6: sem proteção, uma regra ruim travaria também os deploys e ingresses novos.

## Limites

- O Voodu vê só o que chega ao Caddy. O que a Cloudflare responde do cache, bloqueia ou devolve como 52x não aparece.
- O WAF para scanners e abuso. Não inspeciona o corpo da requisição (SQL injection, XSS) nem segura um DDoS de volume: para isso a Cloudflare continua na frente.
- IP real atrás da Cloudflare exige o voodu-caddy v1.0.8 ativo em cada servidor.

## Regras de execução

- Cada milestone é uma sessão ou mais, com testes, e termina com o critério de pronto conferido.
- Commits sem push. Push e `tag(...)` só com o seu OK, um repositório por vez.
- Status: `[ ]` não iniciado, `[~]` em andamento, `[x]` pronto.
