# M3: coleta, armazenamento e API no controller

**Objetivo:** guardar cada requisição no servidor e responder às perguntas da tela.

## Tarefas

1. `internal/traffic/tailer.go`: lê o `traffic.log`, sobrevive à troca de arquivo e guarda a posição, para não perder nem contar duas vezes em um restart. Reusar o que servir do `ingress_sampler.go`.
2. `internal/traffic/enrich.go`:
   - país pela base DB-IP Lite, baixada uma vez por mês, com verificação antes de trocar o arquivo;
   - navegador, sistema e dispositivo pelo User-Agent; o texto original não é guardado;
   - path sem query string, com IDs agrupados (`/users/:id`).
3. `internal/traffic/store.go`: arquivos NDJSON em `/opt/voodu/traffic`, com permissão 0600.
   - `recent/<dia>-<hora>.ndjson`: as últimas 24h, **com IP**;
   - `requests/<dia>.ndjson.gz`: até 7 dias, **sem IP**;
   - `hourly/<dia>.ndjson`: até 30 dias, totais por host, país e response;
   - `visitor`: hash de IP e User-Agent com um sal que muda todo dia e é destruído depois de 24h. É o que conta visitantes sem guardar o IP.
4. `internal/traffic/purge.go`, a cada 10 minutos: copia cada hora vencida para `requests/` sem o IP e apaga o arquivo da hora. Apaga dias vencidos e, no limite de disco, os mais antigos. Se faltar espaço no servidor, a coleta para antes de atrapalhar os apps.
   - A troca de arquivo é atômica (arquivo temporário e rename), para um restart no meio não perder nem duplicar uma hora.
   - Excluir um IP reescreve só os arquivos de `recent/`, no máximo 25, e os logs do Caddy.
5. API, com escopo `read`:
   - `GET /api/pat/v1/traffic/summary` e `/series`;
   - `GET /api/pat/v1/traffic/top?by=host|country|path|browser|os|device`;
   - filtros: `range`, `host`, `country`, `status`, `path`, `browser`, `os`, `device`.
6. API com escopo novo `traffic`: `top?by=ip`, filtro `ip` e `DELETE /traffic/ips/{ip}`. A consulta e a exclusão por IP entram no trail de atividade, sem o IP escrito nele.
7. CLI: `vd traffic enable`, `disable` e `status`.

## Regras que evitam número errado

- Visitantes em 7 e 30 dias são a **soma dos únicos de cada dia**. A API devolve essa informação e a tela a mostra.
- Com um filtro que não existe em 30 dias, a API responde 422. Nunca ignora o filtro em silêncio.
- Host que não pertence a nenhum ingress entra como `other`, para um scanner não encher a base com nomes inventados.

## Testes

- Troca de arquivo no meio da leitura, linha cortada, restart, relógio na virada do dia.
- IP some de todos os arquivos depois do prazo (busca pelos bytes na pasta).
- Benchmark da tela inteira, com 2 núcleos: até 300 ms com 50 mil requisições e até 3 s com 1 milhão. A resposta fica 30s em cache de memória, no controller, e a leitura passa por uma interface, para trocar o formato depois sem mexer na API.
- Restart entre copiar e apagar uma hora: nada duplicado.

## Pronto quando

- Um dia real em netcup e oci tem total compatível com o `req_count` das métricas atuais, que conta por outro caminho.
- `docs` explica os endpoints, e o PAT antigo recebe um erro claro ao pedir IPs.
