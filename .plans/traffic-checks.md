# Traffic: conferências em servidor real

Traffic Analytics, Configurations, WAF, limites e alertas estão prontos, testados no código e publicados.
Falta provar em um servidor de verdade. Quando tudo aqui passar, apague este arquivo.

O plano completo, com os 9 milestones e as decisões, está no git: `git show 0fa7c06:.plans/traffic/README.md`.

## 1. Coleta

- [ ] Um acesso que vem pela Cloudflare grava o IP do visitante, e não o da Cloudflare nem o do Docker.
- [ ] Um acesso a um host DNS-only de dois níveis aparece na tela, com IP e país certos.
- [ ] O total de um dia é compatível com o `req_count` das métricas, que conta por outro caminho.
- [ ] Um PAT sem o escopo `traffic` recebe um erro claro.
- [ ] Com um servidor fora do ar, a tela abre e diz desde quando ele não envia dados.

## 2. Privacidade

- [ ] O IP some do servidor e do banco 24h depois da requisição.
- [ ] Um site parado não guarda IP no log do Caddy por mais de uma hora e meia.
- [ ] Um IP excluído em Configurations não aparece mais no banco, nos arquivos de tráfego nem nos logs do Caddy.

## 3. Configurations

- [ ] Mudar uma opção chega a todos os servidores, e a tela mostra qual aplicou e qual falhou.
- [ ] Com HTTP para HTTPS ligado, `http://` responde 308.

## 4. WAF

- [ ] Uma semana em `record`, sem marcar acesso legítimo. Só então `block`, começando por um host pouco importante.
- [ ] Do pico de 4xx no gráfico até a regra em `record`: menos de um minuto, no celular.
- [ ] Um teste de carga recebe 429 sem afetar outro IP, e os webhooks de pagamento continuam entrando.
- [ ] `vd waf off` no servidor desliga na hora, e o job da webui não liga de novo.

## 5. Alertas

- [ ] Um 5xx forçado em um host de teste avisa em até 6 minutos e avisa de novo quando normaliza.
