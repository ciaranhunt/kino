CREATE UNIQUE INDEX users_one_administrator
    ON users(role) WHERE role = 'administrator';
