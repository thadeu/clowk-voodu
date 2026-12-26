# M3: coleta no controller e dump

**Objetivo:** cada servidor transforma o log do Caddy em NDJSON pronto e o entrega ao poller, como já faz com metrics e activity.

O controller não responde perguntas da tela. Quem filtra e soma é o Rails (M4). O NDJSON fica no servidor só para releitura.

## Tarefas

1. `internal/traffic/tailer.go`: lê o `traffic.log`, sobrevive à troca de arquivo e guarda a posição, para não perder nem contar duas vezes em um restart. Reusar o que servir do `ingress_sampler.go`.
2. `internal/traffic/enrich.go`:
   - país pela base DB-IP Lite, baixada uma vez por mês, com verificação antes de trocar o arquivo;
   - navegador, sistema e dispositivo pelo User-Agent; o texto original não é guardado;
   - path sem query string, com IDs agrupados (`/users/:id`);
   - `id` único por requisição, para o Rails fazer upsert;
   - `visitor`: hash de IP e User-Agent com um sal que muda todo dia e é destruído depois de 24h. Conta visitantes sem precisar do IP;
   - host que não pertence a nenhum ingress vira `other`, para um scanner não encher a base com nomes inventados.
3. `internal/traffic/writer.go`: NDJSON em `/opt/voodu/traffic`, com permissão 0600.
   - `recent/<dia>-<hora>.ndjson`: as últimas 24h, **com IP**;
   - `requests/<dia>-<hora>.ndjson.gz`: até 7 dias, **sem IP**. Um arquivo por hora: arquivar de novo troca só aquela hora.
4. `internal/traffic/purge.go`, a cada 10 minutos: copia cada hora vencida para `requests/` sem o IP e apaga o arquivo da hora. Apaga dias vencidos e, no limite de disco, os mais antigos. Se faltar espaço no servidor, a coleta para antes de atrapalhar os apps. A troca de arquivo é atômica.
5. API de PAT, com o escopo novo `traffic`, porque o dump leva IP:
   - `GET /api/pat/v1/traffic/dump?since=<unix>`: uma linha NDJSON por requisição, no contrato de `/metrics/dump`;
   - `POST /api/pat/v1/traffic/forget`, com o IP no corpo, porque a URL vai para os logs: tira o IP de `recent/` e dos logs do Caddy. Entra no trail de atividade sem o IP escrito nele.
6. CLI: `vd traffic enable`, `disable` e `status`.

## Testes

- Troca de arquivo no meio da leitura, linha cortada, relógio na virada do dia.
- Restart entre copiar e apagar uma hora: nada duplicado, nada perdido.
- Dump com `since`: nenhuma requisição do mesmo segundo se perde quando o poller pede com sobreposição.
- IP some de todos os arquivos depois do prazo (busca pelos bytes na pasta).

## Pronto quando

- Um dia real em netcup e oci tem total compatível com o `req_count` das métricas atuais, que conta por outro caminho.
- Um PAT sem o escopo `traffic` recebe um erro claro.
