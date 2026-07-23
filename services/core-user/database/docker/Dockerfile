FROM ruby:3.3

RUN gem install mysql2 ridgepole:3.2.1

WORKDIR /app

COPY database/config ./database/config
COPY database/schemas ./database/schemas

CMD ["ridgepole", "--config", "database/config/ridgepole.yaml", "-E", "local", "--apply", "-f", "database/schemas/Schemafile"]
