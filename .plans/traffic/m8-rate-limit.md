# M8: Slow down e "Only through Cloudflare"

**Objetivo:** segurar quem insiste e fechar o atalho que pula a Cloudflare.

## Tarefas

1. Imagem com `caddy-ratelimit`, versão fixa. **Risco:** não é projeto oficial do Caddy e a versão usada é a v0.1.0, de 2024. Por isso vem depois do WAF básico, que não depende dele.
2. Ação `slow_down`: limite, janela e contagem por IP. Responde 429 com `Retry-After`. IPv6 conta por /64, senão um único cliente troca de endereço à vontade.
3. Em `record`, o módulo não sabe só contar. O controller calcula pelas requisições guardadas quantas passariam do limite.
4. Protections prontas: **Too many requests** e **Sign-in guard**. O Sign-in guard precisa que você diga os paths de login de cada host.
5. **Only through Cloudflare**, por host: recusa conexão que não vem das faixas da Cloudflare. Olha o IP da conexão, não o do visitante. Só liga se o host recebeu tráfego da Cloudflare nas últimas 24h; hosts DNS-only como `cloud.ndb` ficariam fora do ar.

## Testes

- O contador sobrevive ao reload; IPs diferentes não se misturam; limite por /64.
- Host DNS-only recusa ligar o "Only through Cloudflare", com explicação.

## Pronto quando

- Um teste de carga recebe 429 sem afetar outro IP, e os webhooks de pagamento continuam entrando.
